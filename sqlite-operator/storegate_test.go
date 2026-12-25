package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// gateFixture is a gate whose log may have 4 MiB, and what the programs of the copy need.
type gateFixture struct {
	*testing.T
	*gate
	dir     string
	held    []time.Duration // for each time that the gate had the write lock
	empties int             // how many tries left a short log
}

func newGateFixture(t *testing.T) *gateFixture {
	t.Helper()
	f := &gateFixture{T: t, dir: t.TempDir()}
	schema, err := store.ReadSchema(t.Context(), `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a BLOB)`)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), store.Options{Dir: f.dir, Schema: schema, BootID: "boot"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f.gate = newGate(s, func(took time.Duration) { f.held = append(f.held, took) })
	f.limits.Size = 4 << 20
	return f
}

func (f *gateFixture) program() *sqlite3.Conn {
	f.Helper()
	c, err := sqlite3.Open(filepath.Join(f.dir, store.FileName))
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { c.Close() })
	f.exec(c, `PRAGMA busy_timeout = 10000; PRAGMA wal_autocheckpoint = 0`)
	return c
}

func (f *gateFixture) exec(c *sqlite3.Conn, sql string) {
	f.Helper()
	if err := c.Exec(sql); err != nil {
		f.Error(err)
	}
}

func (f *gateFixture) log() int64 {
	f.Helper()
	info, err := os.Stat(filepath.Join(f.dir, store.FileName+"-wal"))
	if err != nil {
		f.Fatal(err)
	}
	return info.Size()
}

func (f *gateFixture) write(c *sqlite3.Conn, n int) {
	f.Helper()
	f.exec(c, fmt.Sprintf(`INSERT INTO t VALUES ('%d', randomblob(20000))`, n))
}

// transaction is one of the agent, after which the gate looks at the log.
func (f *gateFixture) transaction() {
	f.Helper()
	if err := f.gate.Update(func(replica.Tx) error { return nil }); err != nil {
		f.Fatal(err)
	}
	select {
	case e := <-f.emptying:
		f.ended(e)
	default:
	}
}

func (f *gateFixture) ended(e emptied) {
	f.Helper()
	if f.gate.emptied(e); e.err != nil {
		f.Fatal(e.err)
	}
	if e.Done {
		f.empties++
	}
}

// try waits for the end of a try that began, and says whether there was one.
func (f *gateFixture) try() bool {
	f.Helper()
	if f.emptying == nil {
		return false
	}
	f.ended(<-f.emptying)
	return true
}

// Programs read all the time, in short transactions that overlap, so one of them always has
// a mark in the log. It still starts again from its front, also when the program that
// writes makes its own checkpoints. How long it gets meanwhile depends on the disk. The large
// transactions have a pace that a slow disk keeps up with, see
// plans/open-problems/the-log-grows-beside-a-program-that-writes-faster-than-the-disk.md.
func TestOverlappingReadsDoNotKeepTheLog(t *testing.T) {
	for _, c := range []struct {
		name             string
		checkpoint, rows int
		pause            time.Duration
	}{
		{"single edits", 0, 1, 0},
		{"single edits and SQLite's own checkpoints", 1000, 1, 0},
		{"large transactions and SQLite's own checkpoints", 1000, 400, 500 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGateFixture(t)
			ctx, stop := context.WithCancel(t.Context())
			programs := sync.WaitGroup{}
			for i := range 3 {
				reader := f.program()
				programs.Go(func() {
					for ctx.Err() == nil {
						f.exec(reader, `BEGIN; SELECT count(*) FROM t`)
						time.Sleep(time.Duration(10+5*i) * time.Millisecond)
						f.exec(reader, `COMMIT`)
					}
				})
			}
			writer := f.program()
			f.exec(writer, fmt.Sprintf(`PRAGMA synchronous = NORMAL; PRAGMA wal_autocheckpoint = %d`, c.checkpoint))
			programs.Go(func() {
				for n := 0; ctx.Err() == nil; n++ {
					f.exec(writer, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT '%d-' || i, randomblob(20000) FROM n`, c.rows, n))
					time.Sleep(c.pause)
				}
			})
			for end := time.Now().Add(30 * time.Second); f.empties < 3 && time.Now().Before(end); {
				f.transaction()
			}
			stop()
			programs.Wait()
			if f.empties < 3 {
				t.Errorf("the log was emptied %d times, and has %d MiB", f.empties, f.log()>>20)
			}
		})
	}
}

// A program that keeps a transaction open stops each try, so the pauses get longer.
func TestALongReadStopsFewCommits(t *testing.T) {
	f := newGateFixture(t)
	writer, reader := f.program(), f.program()
	for n := range 300 {
		f.write(writer, n)
	}
	f.exec(reader, `BEGIN; SELECT count(*) FROM t`)
	f.write(writer, 300)

	f.checking = true
	if f.transaction(); f.try() || !f.emptyDue().IsZero() {
		t.Error("a try began during the check of the indexes")
	}
	f.checking = false
	for _, pause := range []time.Duration{2, 4, 8, 10, 10} {
		if f.emptyPause == 0 {
			f.emptyPause = firstEmptyPause // The wait of 200 ms alone has a pause of 2 s.
		}
		f.emptyAt = time.Time{}
		f.held = nil
		if f.transaction(); !f.try() || slices.Max(f.held) < f.limits.Wait {
			t.Fatalf("beside a reader, the programs waited for %s", f.held)
		}
		if left := time.Until(f.emptyDue()); left > pause*time.Second+time.Second || left < (pause-1)*time.Second {
			t.Errorf("the next try comes after %s, want %d s", left, pause)
		}
		if f.transaction(); f.try() {
			t.Error("the next try came at once")
		}
	}

	// The copy is quiet, and the reader is still there.
	now := time.Now()
	if err := f.rest(now, 0); err != nil || f.log() == 0 {
		t.Fatalf("a quiet copy beside a reader has a log of %d bytes, and the error %v", f.log(), err)
	}
	if left := time.Until(f.emptyDue()); left < quietEmptyPause/2 {
		t.Errorf("a quiet copy looks again after %s", left)
	}
	f.exec(reader, `COMMIT`)
	if err := f.emptyLog(now.Add(2 * quietEmptyPause)); err != nil || !f.try() || f.log() != 0 {
		t.Errorf("a quiet copy has a log of %d bytes, and the error %v", f.log(), err)
	}
	if err := f.emptyLog(now.Add(4 * quietEmptyPause)); err != nil || !f.emptyDue().IsZero() {
		t.Errorf("a copy with a short log looks again at %s, and has the error %v", f.emptyDue(), err)
	}
}

// The log of a copy can be long when the agent starts, and no program writes.
func TestARestEmptiesALongLog(t *testing.T) {
	f := newGateFixture(t)
	writer := f.program()
	for n := range 300 {
		f.write(writer, n)
	}
	if err := f.rest(time.Now(), 0); err != nil || !f.try() || f.log() != 0 {
		t.Errorf("a quiet copy has a log of %d bytes, and the error %v", f.log(), err)
	}
}

// A program that writes has more time without a wait than with one.
func TestThePauseAfterALongWait(t *testing.T) {
	limits := store.LogLimits{Size: 1, Large: 100}
	for _, c := range []struct {
		name string
		e    emptied
		want time.Duration
	}{
		{"a usual log", emptied{Emptied: store.Emptied{Size: 100, Held: 100 * time.Millisecond, Done: true}, took: 300 * time.Millisecond}, 300 * time.Millisecond},
		{"a slow disk", emptied{Emptied: store.Emptied{Size: 100, Done: false}, took: 30 * time.Second}, 30 * time.Second},
		{"a log that is far too long", emptied{Emptied: store.Emptied{Size: 101, Held: 2 * time.Second, Done: true}, took: 3 * time.Second}, 20 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := &gate{limits: limits, held: func(time.Duration) {}, restAt: time.Now(), stopEmpty: func() {}}
				if g.emptied(c.e); time.Until(g.emptyDue()) != c.want {
					t.Errorf("the next try comes after %s, want %s", time.Until(g.emptyDue()), c.want)
				}
			})
		})
	}
}
