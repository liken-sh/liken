package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func TestTheStateNeedsADisk(t *testing.T) {
	err := checkDisk("/dev/shm")
	if err == nil || !strings.Contains(err.Error(), "tmpfs") {
		t.Errorf("got %v for a directory in memory", err)
	}
	equal(t, checkDisk("/does/not/exist") != nil, true)
}

func TestOneAgentHasTheState(t *testing.T) {
	dir := t.TempDir()
	release, err := lockState(t.Context(), dir, "agent")
	check(t, err)
	second, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = lockState(second, dir, "agent")
	equal(t, errors.Is(err, context.DeadlineExceeded), true)
	got := make(chan error, 1)
	go func() {
		release, err := lockState(t.Context(), dir, "agent")
		if err == nil {
			release()
		}
		got <- err
	}()
	release()
	check(t, <-got)
}

func TestAFullDiskIsKnown(t *testing.T) {
	equal(t, isFull(fmt.Errorf("writing: %w", syscall.ENOSPC)), true)
	equal(t, isFull(errors.New("another")), false)
}

// TestTheReserveOfAFullDisk gives the reserve up once, and takes it again when
// there is twice as much room.
func TestTheReserveOfAFullDisk(t *testing.T) {
	const size = 1 << 20
	free, changes := int64(1<<40), 0
	s := &space{dir: t.TempDir(), free: func(string) (int64, error) { return free, nil }, changed: func() { changes++ }}
	s.reserve = store.Reserve{Path: filepath.Join(s.dir, "reserve"), Size: size}
	s.keep()
	for _, tc := range []struct {
		free int64
		full bool
	}{{3 * noSpace, false}, {noSpace - 1, true}, {2*size - 1, true}, {2 * size, false}} {
		free = tc.free
		s.look()
		equal(t, s.full(), tc.full)
		_, err := os.Stat(s.reserve.Path)
		equal(t, err != nil, tc.full)
	}
	equal(t, changes, 4) // Room and the reserve go, and both come back.
}

func TestTheConditionOfAFullDisk(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	a.hasCondition(sqlite.DiskFull, "False", "")
	agent := a.agent.Load()
	agent.space.release()
	a.hasCondition(sqlite.DiskFull, "True", "ReserveReleased")
	a.ask(func(l *live) error { l.checkAt = time.Now(); return nil })
	eventually(t, "the check of the indexes waits for room", func() bool {
		return a.saved().CheckAt.After(time.Now().Add(quick.CheckIndexes/48)) && len(a.saved().Checked) == 0
	})
	agent.space.look()
	a.hasCondition(sqlite.DiskFull, "False", "")
}
