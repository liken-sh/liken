package store

import (
	"errors"
	"flag"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// commitAfter ends a transaction later, but before the test ends.
func commitAfter(t *testing.T, p *sqlite3.Conn, after time.Duration) {
	var ended sync.WaitGroup
	ended.Go(func() {
		time.Sleep(after)
		p.Exec(`COMMIT`)
	})
	t.Cleanup(ended.Wait)
}

// The watch also waits for the lock of a program whose transaction has written to the
// log, and it holds the connection of the store meanwhile.
func TestTryUpdateDoesNotWaitForAProgram(t *testing.T) {
	const large = `BEGIN IMMEDIATE; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) INSERT INTO t SELECT 'large' || i, hex(randomblob(100)) FROM n`
	for name, c := range map[string]struct {
		transaction string
		watched     bool
		held        time.Duration // 0 is until the end
		want        bool
	}{
		"a free lock":                      {"", false, 0, true},
		"a free lock with a watch":         {"", true, 0, true},
		"a held lock":                      {`BEGIN IMMEDIATE`, false, 0, false},
		"a large transaction with a watch": {large, true, 0, false},
		"a lock that is free soon":         {`BEGIN IMMEDIATE`, false, 20 * time.Millisecond, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			if c.watched {
				watch(t, s)
			}
			p := program(t, dir)
			must(t, p, `PRAGMA cache_size = 5; `+c.transaction)
			if c.watched {
				time.Sleep(20 * time.Millisecond) // The watch sees the log.
			}
			if c.held > 0 {
				commitAfter(t, p, c.held)
			}
			ran, start := 0, time.Now()
			done, err := s.TryUpdate(func(replica.Tx) error { ran++; return nil })
			if waited := time.Since(start); waited > time.Second {
				t.Errorf("it waited for %s", waited)
			}
			if done != c.want || err != nil || (ran == 1) != c.want {
				t.Errorf("got %t and the error %v after %d runs, want %t", done, err, ran, c.want)
			}
		})
	}
}

// The short wait is for one call only.
func TestUpdateAfterARefusedTryUpdateWaits(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN IMMEDIATE`)
	if done, err := s.TryUpdate(func(replica.Tx) error { return nil }); done || err != nil {
		t.Fatalf("got %t and the error %v", done, err)
	}
	commitAfter(t, p, 300*time.Millisecond)
	if err := s.Update(func(replica.Tx) error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestTryUpdateRollsBack(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	wrong := errors.New("wrong")
	if done, err := s.TryUpdate(func(tx replica.Tx) error {
		return errors.Join(tx.SetState(replica.State{Seq: 5}), wrong)
	}); done || !errors.Is(err, wrong) {
		t.Errorf("got %t and the error %v", done, err)
	}
	if state, err := s.state(); err != nil || state.Seq != 0 {
		t.Errorf("the state is %+v, with the error %v", state, err)
	}
	must(t, program(t, dir), `INSERT INTO t VALUES ('a', 'the lock is free')`)
}

// Each call beside a long transaction uses the same wait of the kernel. When nobody
// waits any more, the wait must not keep the lock.
func TestManyRefusedTryUpdatesLeaveOneWait(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN IMMEDIATE`)
	before := runtime.NumGoroutine()
	for range 5 {
		if done, err := s.TryUpdate(func(replica.Tx) error { return nil }); done || err != nil {
			t.Fatalf("got %t and the error %v", done, err)
		}
	}
	if more := runtime.NumGoroutine() - before; more > 1 {
		t.Errorf("%d goroutines still wait", more)
	}
	must(t, p, `COMMIT; PRAGMA busy_timeout = 1000; INSERT INTO t VALUES ('a', 'the lock is free')`)
	if done, err := s.TryUpdate(func(replica.Tx) error { return nil }); !done || err != nil {
		t.Errorf("after the transaction, got %t and the error %v", done, err)
	}
}

var impoliteRounds = flag.Int("impolite.rounds", 3, "how often each operation waits for a program that never pauses")

// Another process commits large transactions without a pause. It gives the lock back for
// a moment only, and each operation of the agent has to get it then.
func TestAProgramThatNeverPauses(t *testing.T) {
	t.Setenv("STORE_TEST_ROWS", "2000")
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, processSchema), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	reports := watch(t, s)
	cmd := startWriter(t, dir, "impolite", 0, 1)
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	until(t, reports, "a commit of the writer", func(c Commit) bool { return c.Seq > 0 })
	p := program(t, dir)
	passed := func(operation func() error) (most int64) {
		t.Helper()
		for range *impoliteRounds {
			before := count(t, p, `SELECT commits FROM writers`)
			if err := operation(); err != nil {
				t.Fatal(err)
			}
			most = max(most, count(t, p, `SELECT commits FROM writers`)-before)
		}
		return most
	}
	update := passed(func() error { return s.Update(func(replica.Tx) error { return nil }) })
	aside := passed(func() error { return setAside(t.Context(), dir, t.TempDir()) })
	t.Logf("up to %d commits passed an Update, and %d a SetAside", update, aside)
	if update > mostPassed || aside > mostPassed {
		t.Errorf("up to %d commits passed an Update, and %d a SetAside, want at most %d", update, aside, mostPassed)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range *impoliteRounds {
		from := openStore(t, t.TempDir(), processSchema)
		if err := Refill(t.Context(), dir, testBoot, from, nil); err != nil {
			t.Error(err)
		}
	}
}

// mostPassed has room for a slow machine. When the agent asked each millisecond, hundreds
// of commits passed it.
const mostPassed = 30

// An Update of the store waits for a program, and keeps the other writers of the store out
// meanwhile. TryUpdate gives up beside it too.
func TestTryUpdateDoesNotWaitForAnUpdate(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN IMMEDIATE; INSERT INTO t VALUES ('one', 'x')`)
	waits := make(chan error, 1)
	go func() { waits <- s.Update(func(replica.Tx) error { return nil }) }()
	for s.writing.TryLock() {
		s.writing.Unlock()
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	done, err := s.TryUpdate(func(replica.Tx) error { t.Error("it ran"); return nil })
	if took := time.Since(start); done || err != nil || took > time.Second {
		t.Errorf("got %t and %v after %s", done, err, took)
	}
	must(t, p, `COMMIT`)
	if err := <-waits; err != nil {
		t.Error(err)
	}
}
