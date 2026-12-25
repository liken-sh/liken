package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// until reads reports until one satisfies the condition. The limit is for a
// commit that was missed, and no wait of the test reaches it.
func until(t *testing.T, reports <-chan Commit, what string, is func(Commit) bool) Commit {
	t.Helper()
	limit := time.After(20 * time.Second)
	for {
		select {
		case c, ok := <-reports:
			if !ok {
				t.Fatalf("the watch ended before %s", what)
			}
			if is(c) {
				return c
			}
		case <-limit:
			t.Fatalf("no report for %s", what)
		}
	}
}

func watch(t *testing.T, s *Store) <-chan Commit {
	t.Helper()
	reports, err := s.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The end of the test's context ends the watch before the store closes.
	t.Cleanup(func() {
		for range reports {
		}
	})
	return reports
}

func TestWatchReportsEveryCommit(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c := program(t, dir)
	must(t, c, `INSERT INTO t VALUES ('before the watch', 'x')`)
	reports := watch(t, s)
	until(t, reports, "the commit before the watch", func(c Commit) bool { return c.Seq == 1 })
	var slowest time.Duration
	for i := int64(2); i < 300; i++ {
		start := time.Now()
		must(t, c, fmt.Sprintf(`INSERT INTO t VALUES ('%d', 'x')`, i))
		got := until(t, reports, fmt.Sprint("commit ", i), func(c Commit) bool { return c.Seq >= i })
		slowest = max(slowest, time.Since(start))
		if got.Seq != i || got.Rescan || got.Err != nil {
			t.Fatalf("commit %d: got %+v", i, got)
		}
	}
	t.Logf("the slowest report came after %s", slowest)
}

func TestTheStoreDoesNotReportItself(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c := program(t, dir)
	row := func(k string) replica.Row {
		return replica.Row{Key: replica.Key{Table: "t", Values: []replica.Value{str(k)}}, Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 1, N: 1}, From: 1}}
	}
	for _, step := range []struct {
		name string
		do   func()
		want bool
	}{
		{"nothing", func() {}, false},
		{"a merge", func() { put(t, s, row("one")) }, false},
		{"a commit of a program", func() { must(t, c, `INSERT INTO t VALUES ('two', 'x')`) }, true},
		{"nothing again", func() {}, false},
		{"a commit that a merge finds first", func() { must(t, c, `INSERT INTO t VALUES ('three', 'x')`); put(t, s, row("four")) }, true},
		{"a commit that changes no row", func() { must(t, c, `UPDATE t SET a = a`) }, false},
		{"a transaction that ends in a rollback", func() { must(t, c, `BEGIN; DELETE FROM t; ROLLBACK`) }, false},
		{"a checkpoint", func() { must(t, c, `PRAGMA wal_checkpoint(TRUNCATE)`) }, false},
	} {
		step.do()
		if got, report, _ := s.look(logEvent{}); report != step.want {
			t.Errorf("%s: got the report %+v: %t", step.name, got, report)
		}
	}
}

// A large transaction writes to the log before its commit, and the commit
// can come after the event.
func TestWatchWaitsForALongTransaction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, BusyLimit: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	reports := watch(t, s)
	c := program(t, dir)
	log := filepath.Join(dir, FileName) + "-wal"
	before, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	must(t, c, `PRAGMA cache_size = 5; BEGIN IMMEDIATE;
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) INSERT INTO t SELECT i, hex(randomblob(200)) FROM n`)
	if after, err := os.Stat(log); err != nil || after.Size() <= before.Size() {
		t.Fatalf("the open transaction wrote nothing to the log: %v, %v", after, err)
	}
	must(t, c, `COMMIT`)
	if got := until(t, reports, "the long transaction", func(c Commit) bool { return c.Seq > 0 }); got.Seq != 3000 {
		t.Errorf("got %+v", got)
	}
}

func TestADeletedLogIsAReport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	reports := watch(t, s)
	if err := os.Remove(filepath.Join(dir, FileName) + "-wal"); err != nil {
		t.Fatal(err)
	}
	got := until(t, reports, "the deleted log", func(c Commit) bool { return c.Err != nil })
	if !got.Rescan || !errors.Is(got.Err, ErrReplaced) {
		t.Errorf("got %+v", got)
	}
	if _, err := s.Watch(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a watch of the deleted log gave the error %v", err)
	}
}

// The agent has to stop while a program keeps its transaction open.
func TestTheWatchEndsDuringATransaction(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reports, err := s.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	// More than the cache holds, so the open transaction writes to the log.
	must(t, p, `PRAGMA cache_size = 1; BEGIN IMMEDIATE; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 5000) INSERT INTO t SELECT i, hex(randomblob(100)) FROM n`)
	time.Sleep(200 * time.Millisecond) // The watch waits for the lock now.
	cancel()
	began := time.Now()
	for range reports {
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the watch ended after %v", took)
	}
	must(t, p, `ROLLBACK`)
	if err := s.View(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil {
		t.Errorf("the store after the watch: %v", err)
	}
	if err := s.Update(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil {
		t.Errorf("the store after the watch: %v", err)
	}
}

// A program commits and takes the write lock again at once, and keeps it. The report of the
// commit does not wait for that. Nothing else of the store waits for the watch either.
func TestTheWatchDoesNotWaitForTheNextTransaction(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	reports := watch(t, s)
	p := program(t, dir)
	for i := range int64(20) {
		must(t, p, fmt.Sprintf(`BEGIN IMMEDIATE; INSERT INTO t VALUES ('%d', 'x'); COMMIT; BEGIN IMMEDIATE`, i))
		start := time.Now()
		until(t, reports, fmt.Sprint("commit ", i+1), func(c Commit) bool { return c.Seq == i+1 })
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("the report of commit %d came after %s", i+1, took)
		}
		start = time.Now()
		if done, err := s.TryUpdate(func(replica.Tx) error { return nil }); done || err != nil {
			t.Errorf("TryUpdate beside a transaction gave %t, %v", done, err)
		}
		if err := s.Rest(); err != nil {
			t.Error(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("TryUpdate and Rest took %s", took)
		}
		must(t, p, `ROLLBACK`)
	}
}
