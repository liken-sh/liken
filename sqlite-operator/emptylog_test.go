package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A program ends a long read when nobody writes any more, so no commit tells the agent to
// look again.
func TestTheAgentEmptiesTheLogOfAQuietCopy(t *testing.T) {
	a := newWorld(t, "a-keeper").nodes["a-keeper"].start().use()
	a.ask(func(l *live) error { l.gate.limits.Size = 1 << 20; return nil })
	reader, err := sqlite3.Open(filepath.Join(a.copyDir(), store.FileName))
	check(t, err)
	defer reader.Close()
	check(t, reader.Exec(`BEGIN; SELECT count(*) FROM plays`))
	check(t, a.program.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 20000) INSERT INTO plays SELECT 'film-' || i, i FROM n`))
	eventually(t, "the copy rests", a.rests)
	eventually(t, "the end of a try beside the reader", func() bool {
		ended := make(chan bool, 1)
		a.ask(func(l *live) error {
			ended <- l.gate.emptying == nil && !l.gate.emptyAt.IsZero()
			return nil
		})
		return <-ended
	})
	size := func() int64 { // It does not wake the loop of the copy.
		info, err := os.Stat(filepath.Join(a.copyDir(), store.FileName+"-wal"))
		check(t, err)
		return info.Size()
	}
	if size() < 1<<20 {
		t.Fatalf("beside a reader, the log has %d bytes", size())
	}
	check(t, reader.Exec(`COMMIT`))
	a.ask(func(l *live) error { // The long pause is over in a moment.
		l.gate.emptyAt = time.Now().Add(100*time.Millisecond - quietEmptyPause)
		return nil
	})
	eventually(t, "the log is empty", func() bool { return size() == 0 })
}

// A try has a connection of its own. When that one fails for a reason that is not in the
// file, the copy goes on.
func TestATryThatFails(t *testing.T) {
	a := newWorld(t, "a-keeper").nodes["a-keeper"].start().use()
	for _, c := range []struct {
		err  error
		ends bool
	}{
		{unix.EMFILE, false},
		{store.ErrMemory, false},
		{store.ErrBusy, false},
		{sqlite3.CANTOPEN, false},
		{context.DeadlineExceeded, false},
		{store.ErrDamaged, true},
		{store.ErrReplaced, true},
		{unix.EIO, true},
		{unix.ENOSPC, true},
	} {
		t.Run(c.err.Error(), func(t *testing.T) {
			got := make(chan error, 1)
			a.ask(func(l *live) error {
				l.gate.stopEmpty = func() {}
				got <- l.emptied(emptied{err: fmt.Errorf("emptying the log: %w", c.err)})
				return nil
			})
			if err := <-got; errors.Is(err, c.err) != c.ends {
				t.Errorf("the copy closes: %t, want %t", err != nil, c.ends)
			}
		})
	}
}

// A copy that closes hears of an error of the disk from the try that ran, and nobody else does.
func TestTheDiskErrorOfACopyThatCloses(t *testing.T) {
	for name, with := range map[string]error{"another error ends it": errors.New("another error"), "a damaged file can be read": errReadable} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a", "b-keeper")
			a := w.nodes["a"]
			a.start().use()
			a.ask(func(l *live) error {
				tried := make(chan emptied, 1)
				tried <- emptied{err: fmt.Errorf("emptying the log: %w", unix.EIO)}
				l.gate.emptying, l.gate.stopEmpty = tried, func() {}
				return with
			})
			a.hasCondition(sqlite.DiskFailed, "True", "emptying the log")
		})
	}
}
