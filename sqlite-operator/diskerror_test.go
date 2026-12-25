package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestADiskThatFails has a copy that works again after each error, as when only one
// page of the disk is bad.
func TestADiskThatFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.becomesWhole()
	b.hasCondition(sqlite.DiskFailed, "False", "NoDiskError")
	fails := func(text string) {
		b.ask(func(*live) error { return fmt.Errorf("%s: %w", text, sqlite3.IOERR_READ) })
	}
	fails("reading page 7")
	b.hasCondition(sqlite.DiskFailed, "True", "reading page 7")
	fails("reading page 8")
	b.hasCondition(sqlite.DiskFailed, "True", "ReadOrWriteFailed")
	a.notify().durable(a.set("after", 1)) // b works.
	b.hasCondition(sqlite.Ready, "True", "")
	b.hasCondition(sqlite.DiskFailed, "True", "ReadOrWriteFailed")
	b.hasMetric(`sqlite_disk_failed{database="progress",namespace="test"} 1`)
	equal(t, w.api.posted("CopyDamaged")+w.api.posted("DamageNotConfirmed"), 0)
	equal(t, w.api.posted("ReadOrWriteFailed"), 1)

	// It outlives the agent, and ends by itself.
	leave := func(left time.Duration) {
		b.stop()
		equal(t, strings.Contains(b.saved().DiskError.Text, "reading page"), true)
		b.changeSaved(func(f *facts) { f.DiskError.At = time.Now().Add(left - quick.CheckIndexes - quick.CheckIndexes/24) })
		b.start()
	}
	leave(time.Hour)
	b.hasCondition(sqlite.DiskFailed, "True", "")
	leave(2 * time.Second)
	b.hasCondition(sqlite.DiskFailed, "True", "")
	b.hasCondition(sqlite.DiskFailed, "False", "")
}

// TestAnErrorThatTheDiskCannotNote has a disk that takes no write at all and works again
// after a new start of the node. Only the object can still have the error.
func TestAnErrorThatTheDiskCannotNote(t *testing.T) {
	for name, before := range map[string]diskError{
		"no note":                       {},
		"an old note of the same error": {time.Now().Add(-50 * 24 * time.Hour), "reading page 7"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a", "b-keeper")
			a := w.nodes["a"]
			a.start().use()
			a.hasCondition(sqlite.DiskFailed, "False", "NoDiskError")
			a.ask(func(*live) error { return fmt.Errorf("reading page 7: %w", sqlite3.IOERR_READ) })
			a.hasCondition(sqlite.DiskFailed, "True", "reading page 7")
			a.stop()
			good := w.api.posted("NoDiskError") // of the first report
			a.changeSaved(func(f *facts) { f.DiskError = before })
			a.start()
			a.hasMetric(`sqlite_disk_failed{database="progress",namespace="test"} 1`)
			eventually(t, "the copy works", func() bool { return a.shows().open })
			a.hasCondition(sqlite.DiskFailed, "True", "reading page 7")
			eventually(t, "the disk has it now", func() bool { return time.Since(a.saved().DiskError.At) < time.Minute })
			a.stop()
			equal(t, w.api.posted("NoDiskError"), good)
		})
	}
}

// shows is the board of the copy, which is empty before the agent has one.
func (m *machine) shows() shown {
	agent := m.agent.Load()
	if agent == nil {
		return shown{}
	}
	agent.mu.Lock()
	d := agent.databases[mustUID(databaseUID)]
	agent.mu.Unlock()
	if d == nil {
		return shown{}
	}
	return d.board.read()
}

// TestABootAfterTwoDaysOfErrors has a disk that failed long before the boot and takes no
// write after it. A boot repairs no disk, so the time without an error begins again.
func TestABootAfterTwoDaysOfErrors(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper")
	a := w.nodes["a"]
	a.start().use()
	a.ask(func(*live) error { return fmt.Errorf("reading page 7: %w", sqlite3.IOERR_READ) })
	a.hasCondition(sqlite.DiskFailed, "True", "reading page 7")
	a.stop()
	a.changeSaved(func(f *facts) { f.DiskError = diskError{} })
	good, held := w.api.posted("NoDiskError"), w.api.copies(t)["a"]
	for i := range held.Status.Conditions {
		held.Status.Conditions[i].LastTransitionTime = time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	}
	w.api.put("databasecopies", held)
	var refuses atomic.Bool
	refuses.Store(true)
	hookDisk(t, a.path("state"), func(op, _, _ string, _ int64) error {
		if refuses.Load() && !strings.HasPrefix(op, "read") {
			return unix.EROFS
		}
		return nil
	})
	a.boot = "boot-2"
	a.start()
	eventually(t, "the agent has looked at the object", func() bool { return a.shows().disk.Text != "" })
	a.hasCondition(sqlite.DiskFailed, "True", "")
	refuses.Store(false) // A good disk does not end it either.
	a.use()
	a.hasCondition(sqlite.DiskFailed, "True", "")
	eventually(t, "the disk has the error now", func() bool { return time.Since(a.saved().DiskError.At) < time.Minute })
	a.stop()
	equal(t, w.api.posted("NoDiskError"), good)
}

// TestASecondReadThatCannotTell has a report of damage. A refill would lose the
// edits that only this file has.
func TestASecondReadThatCannotTell(t *testing.T) {
	for _, tc := range []struct {
		name string
		put  func(dir string) error
		sure bool
		err  error
	}{
		{"the file cannot be read", func(dir string) error {
			return errors.Join(unix.Mkfifo(filepath.Join(dir, store.FileName), 0o600),
				os.WriteFile(filepath.Join(dir, store.FileName+"-wal"), nil, 0o600), os.WriteFile(filepath.Join(dir, store.FileName+"-shm"), nil, 0o600))
		}, false, store.ErrNotRegular},
		{"the log is missing", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, store.FileName), []byte("no database"), 0o600)
		}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &nodeAgent{state: newState(t), cfg: agentConfig{RunDir: t.TempDir()}, databases: map[uid]*database{}}
			d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
			check(t, os.MkdirAll(d.dir(), 0o755))
			check(t, tc.put(d.dir()))
			sure, err := d.sure(t.Context())
			equal(t, sure, tc.sure)
			equal(t, errors.Is(err, tc.err), true)
		})
	}
}

func TestTheSpaceOfADiskThatCannotTell(t *testing.T) {
	broken := errors.New("input/output error")
	for _, tc := range []struct {
		name     string
		free     int64
		err      error
		released bool
		want     bool
	}{
		{"there is room", 1 << 40, nil, false, false},
		{"there is little room", 1, nil, false, true},
		{"nobody knows", 0, broken, false, false},
		{"nobody knows, and the disk was full", 0, broken, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &space{free: func(string) (int64, error) { return tc.free, tc.err }, reserve: store.Reserve{Size: 1 << 20}, released: tc.released}
			equal(t, s.short(), tc.want)
		})
	}
	s := &space{reserve: store.Reserve{Path: filepath.Join(t.TempDir(), "missing", "reserve"), Size: 1 << 20}, changed: func() {}}
	s.keep()
	equal(t, s.full(), false)
}

// TestAFindingOfADiskIsNoDamage has the texts that SQLite gives when a check cannot
// read a page.
func TestAFindingOfADiskIsNoDamage(t *testing.T) {
	c, err := sqlite3.Open(":memory:")
	check(t, err)
	defer c.Close()
	for _, tc := range []struct {
		text string
		is   error
	}{
		{"ok", nil},
		{"Tree 2 page 3: unable to get the page. error code=266", sqlite3.IOERR},
		{"Tree 2 page 3: unable to get the page. error code=7", store.ErrMemory},
		{"row 7 missing from index plays_by_day", store.ErrDamaged},
	} {
		t.Run(tc.text, func(t *testing.T) {
			got := findings(c, "SELECT "+sqlite3.Quote(tc.text))
			equal(t, errors.Is(got, tc.is), true)
			equal(t, errors.Is(got, store.ErrDamaged), tc.is == store.ErrDamaged)
			equal(t, isDiskError(got), tc.is == error(sqlite3.IOERR))
		})
	}
}
