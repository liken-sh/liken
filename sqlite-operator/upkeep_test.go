package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// plenty is a disk with room.
func plenty() *space {
	return &space{free: func(string) (int64, error) { return math.MaxInt64 / 2, nil }}
}

// TestTheUpkeepOfADiskThatTakesNothing has a disk that fails, and the agent wants
// to save exactly that. The next agent has to know it.
func TestTheUpkeepOfADiskThatTakesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  func(*nodeAgent) string // It takes nothing.
	}{
		{"the disk", func(a *nodeAgent) string { return a.state.saved() }},
		{"the memory of the node", func(a *nodeAgent) string { return a.cfg.RunDir }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &nodeAgent{state: newState(t), space: plenty(), cfg: agentConfig{RunDir: t.TempDir(), Pace: quick}, databases: map[uid]*database{}}
			f := facts{UID: mustUID(databaseUID), Peers: map[string]bool{}}
			d := newDatabase(t.Context(), a, f)
			d.found(store.ErrDamaged, "an earlier one")
			hookDisk(t, tc.dir(a), func(op, _, _ string, _ int64) error {
				if op == "write" {
					return unix.EIO
				}
				return nil
			})
			d.forget()
			d.found(store.ErrDamaged, "plays")
			d.noteDiskError(sqlite3.IOERR_READ)
			d.readLater("1800000000")

			f, _ = a.state.read(d.uid)
			next := newDatabase(t.Context(), a, f)
			equal(t, next.Finding, finding{Text: store.ErrDamaged.Error(), Table: "plays"})
			equal(t, next.DiskError.Text, sqlite3.IOERR_READ.Error())
			equal(t, len(next.Rereads), 1)
		})
	}
}

// TestTheTimeOfADiskErrorThatRepeats has a copy that stays closed, and gives a long
// error every few seconds.
func TestTheTimeOfADiskErrorThatRepeats(t *testing.T) {
	a := &nodeAgent{state: newState(t), space: plenty(), cfg: agentConfig{RunDir: t.TempDir(), Pace: quick}, databases: map[uid]*database{}}
	d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
	long := fmt.Errorf("%s: %w", strings.Repeat("ä", 900), sqlite3.IOERR_READ)
	d.noteDiskError(long)
	first := d.DiskError
	time.Sleep(time.Millisecond)
	d.noteDiskError(long)
	equal(t, d.DiskError, first)
	d.noteDiskError(sqlite3.IOERR_WRITE)
	equal(t, d.DiskError.Text, sqlite3.IOERR_WRITE.Error())
}
