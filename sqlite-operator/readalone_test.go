package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// lockOut takes the lock that SQLite takes for a moment when it changes the file as a
// whole. No other connection can read then.
func lockOut(t *testing.T, dir string) (unlock func()) {
	f, err := os.OpenFile(filepath.Join(dir, store.FileName), os.O_RDWR, 0)
	check(t, err)
	const sharedFirst, sharedSize = 0x40000002, 510 // of the file format of SQLite
	check(t, unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Start: sharedFirst, Len: sharedSize}))
	return func() { f.Close() }
}

// TestAReadThatMeetsALock has the reads that decide whether a file is damaged. A lock says
// nothing about that, and a try to repair that it ended must not call a person.
func TestAReadThatMeetsALock(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	b.start().use()
	b.stop()
	b.program.kill()

	// On the fake clock, only the wait for the lock takes time.
	synctest.Test(t, func(t *testing.T) {
		unlock := lockOut(t, b.copyDir())
		start := time.Now()
		err := checkFile(t.Context(), b.copyDir(), "PRAGMA integrity_check")
		equal(t, errors.Is(err, store.ErrBusy), true)
		equal(t, errors.Is(err, store.ErrDamaged), false)
		equal(t, time.Since(start) >= lockWait, true)

		time.AfterFunc(lockWait/2, unlock)
		start = time.Now()
		check(t, checkFile(t.Context(), b.copyDir(), "PRAGMA integrity_check"))
		equal(t, time.Since(start) >= lockWait/2, true)
	})
}
