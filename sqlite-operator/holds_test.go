package main

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestASlowCopyHoldsUpNoOther has a copy whose files take long to open.
func TestASlowCopyHoldsUpNoOther(t *testing.T) {
	h := &holds{state: t.TempDir()}
	slow, _ := h.of("one", fileID{1, 1})
	slow.mu.Lock()
	defer slow.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- h.guard("two", fileID{1, 2}) }()
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(within):
		t.Fatal("the other copy waits")
	}
	h.drop("two")
	equal(t, len(h.copies), 1)
}

func TestACopyThatDidNotOpenIsTriedAgain(t *testing.T) {
	h := &holds{state: t.TempDir()}
	defer h.close()
	taken, err := lockCopy(h.state, fileID{1, 1}, exclusive)
	check(t, err)
	equal(t, h.guard("target", fileID{1, 1}) != nil, true)
	equal(t, len(h.copies)+len(h.targets), 0)
	check(t, taken.Close())
	check(t, h.guard("target", fileID{1, 1}))
	// Its files are away, and the lock stays.
	equal(t, h.acquire("target", fileID{1, 1}, t.TempDir()) != nil, true)
	_, err = lockCopy(h.state, fileID{1, 1}, exclusive)
	equal(t, errors.Is(err, unix.EAGAIN), true)
	equal(t, len(h.copies), 1)
}
