package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func logSize(t *testing.T, dir string) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, FileName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func emptyLog(t *testing.T, s *Store, most int64, limit time.Duration) (held time.Duration, done bool) {
	t.Helper()
	e, err := s.EmptyLog(t.Context(), LogLimits{Size: most, Large: 1 << 40, Wait: limit, MostWait: limit})
	if err != nil {
		t.Fatal(err)
	}
	return e.Held, e.Done
}

func TestEmptyLog(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p, reader := program(t, dir), program(t, dir)
	insert := func(rows int) {
		must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT hex(randomblob(16)), hex(randomblob(1500)) FROM n`, rows))
	}
	must(t, p, `PRAGMA wal_autocheckpoint = 0`)
	insert(20)
	before := logSize(t, dir)
	if _, done := emptyLog(t, s, before, time.Second); !done || logSize(t, dir) != before {
		t.Errorf("a log that is short enough has %d bytes instead of %d", logSize(t, dir), before)
	}

	must(t, reader, `BEGIN; SELECT count(*) FROM t`)
	insert(20)
	if held, done := emptyLog(t, s, 0, 50*time.Millisecond); done || held < 50*time.Millisecond || held > 10*time.Second {
		t.Errorf("beside a reader, it ended after %s, and says %t", held, done)
	}
	must(t, p, `INSERT INTO t VALUES ('after', 'x')`) // The lock is free again.
	insert(mostUnderLock)
	if held, done := emptyLog(t, s, 0, time.Minute); done || held > 0 {
		t.Errorf("beside a reader that is far behind, it held the lock for %s, and says %t", held, done)
	}
	if n := count(t, reader, `SELECT count(*) FROM t`); n != 20 {
		t.Errorf("the reader has %d rows, and its transaction began with 20", n)
	}
	must(t, reader, `COMMIT`)

	// Each page is in the database, and the reader still uses the log.
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	insert(1)
	must(t, reader, `BEGIN; SELECT count(*) FROM t`)
	if held, done := emptyLog(t, s, 0, 50*time.Millisecond); done || held > 10*time.Second || logSize(t, dir) == 0 {
		t.Errorf("the log of a reader has %d bytes, and EmptyLog says %t after %s", logSize(t, dir), done, held)
	}
	must(t, p, `INSERT INTO t VALUES ('at the end', 'x')`)
	must(t, reader, `COMMIT`)
	if _, done := emptyLog(t, s, 0, time.Second); !done || logSize(t, dir) != 0 {
		t.Errorf("with no reader, the log has %d bytes, and EmptyLog says %t", logSize(t, dir), done)
	}
	insert(1)
	if n := count(t, reader, `SELECT count(*) FROM t`); n != 20+20+1+mostUnderLock+1+1+1 {
		t.Errorf("the file has %d rows", n)
	}
	checkShadow(t, reader)
}

// SetAside copies the database, and nothing may move into it meanwhile. No program waits
// for a try that cannot end.
func TestEmptyLogBesideACopy(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	a, _, err := Examine(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	before := logSize(t, dir)
	if held, done := emptyLog(t, s, 0, time.Minute); done || held > 0 || logSize(t, dir) != before {
		t.Errorf("it held the lock for %s, says %t, and the log has %d bytes instead of %d", held, done, logSize(t, dir), before)
	}
}

// movingFiles runs a program between the sync of EmptyLog and its lock.
type movingFiles struct {
	diskFiles
	afterSync *func()
}

func (f movingFiles) sync() error {
	err := f.diskFiles.sync()
	if do := *f.afterSync; do != nil {
		*f.afterSync = nil
		do()
	}
	return err
}

// A program with synchronous=OFF moves the last pages into the database and syncs nothing.
// Their edits are on the disk only in the log, and the store promised them.
func TestPowerCutsWhileTheLogIsEmptied(t *testing.T) {
	d := newDisk(t)
	var after func()
	s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, movingFiles{diskFiles{d}, &after})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := openProgram(diskFiles{d}.name())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	reader, err := openProgram(diskFiles{d}.name())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	must(t, p, `PRAGMA synchronous = OFF; PRAGMA wal_autocheckpoint = 0`)
	start, promises := len(d.log), []promise{}
	for n := int64(1); n <= 8; n++ {
		must(t, reader, `BEGIN; SELECT count(*) FROM t`)
		must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('a%d', '%d'), ('b%d', hex(randomblob(900)))`, n, n, n))
		if err := s.Sync(); err != nil {
			t.Fatal(err)
		}
		promises = append(promises, promise{len(d.log), n})
		after = func() { must(t, reader, `COMMIT`); must(t, p, `PRAGMA wal_checkpoint(PASSIVE)`) }
		if _, done := emptyLog(t, s, 0, time.Second); !done || len(d.files[diskDatabase+"-wal"]) != 0 {
			t.Fatalf("the log has %d bytes", len(d.files[diskDatabase+"-wal"]))
		}
	}
	r := rand.New(rand.NewPCG(*cutSeed, 3))
	for step := start; step <= len(d.log); step++ {
		image := d.cut(t, step, r)
		got, err := surveyAfterCut(t, readSchema(t, small), image)
		vfs.Unregister(image.name)
		promised := int64(0)
		for _, p := range promises {
			if p.step <= step {
				promised = p.n
			}
		}
		if err != nil || got.torn || got.damaged > 0 || got.shadow > 0 || got.pairs < promised {
			t.Fatalf("a cut at step %d of %d: got %+v and the error %v, and %d commits were promised", step-start, len(d.log)-start, got, err, promised)
		}
	}
}

// emptier is the agent of TestKilledWhileItEmptiesTheLog, in a process of its own.
func emptier(dir string) error {
	s, err := Open(context.Background(), Options{Dir: dir, BootID: testBoot})
	if err != nil {
		return err
	}
	// The kill comes after a moment, but not when the test itself was killed.
	for end := time.Now().Add(time.Minute); time.Now().Before(end); {
		if err := s.Update(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil {
			return err
		}
		if _, err := s.EmptyLog(context.Background(), LogLimits{Wait: 50 * time.Millisecond, MostWait: 50 * time.Millisecond}); err != nil {
			return err
		}
	}
	return errors.New("nobody killed the process")
}

func TestKilledWhileItEmptiesTheLog(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, processSchema), BootID: testBoot})
	if err == nil {
		err = s.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	p, reader := program(t, dir), program(t, dir)
	pick, commits := rand.New(rand.NewPCG(*killSeed, 4)), int64(0)
	for range *kills {
		cmd := exec.CommandContext(t.Context(), os.Args[0])
		cmd.Env = append(os.Environ(), "STORE_TEST_EMPTIER="+dir)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// The kill comes after some commits beside the process.
		until, empty := commits+20+pick.Int64N(60), 0
		for commits < until || empty == 0 {
			must(t, p, `INSERT INTO writers VALUES ('p', 1) ON CONFLICT DO UPDATE SET commits = commits + 1`)
			if commits++; logSize(t, dir) < 20*frameSize {
				empty++
			}
			count(t, reader, `SELECT count(*) FROM t`)
		}
		time.Sleep(time.Duration(pick.IntN(2000)) * time.Microsecond)
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
		if n := count(t, reader, `SELECT commits FROM writers`); n != commits {
			t.Fatalf("the file has %d of %d commits", n, commits)
		}
	}
	checkCopy(t, openStore(t, dir, processSchema), p)
	if n := count(t, reader, `SELECT commits FROM writers`); n != commits {
		t.Errorf("after a start, the file has %d of %d commits", n, commits)
	}
}

// While a program writes all the time, each sync leaves some pages for the next one. A
// program waits only for a sync that is short enough, and for a longer one only when the
// log is far too long.
func TestEmptyLogOnASlowDisk(t *testing.T) {
	const slow = 100 * time.Millisecond
	usual := LogLimits{Large: 1 << 40, Wait: 3 * slow / 2, MostWait: 3 * slow / 2}
	never := LogLimits{Large: 1 << 40, Wait: slow / 2, MostWait: 10 * slow}
	for _, c := range []struct {
		name        string
		limits      LogLimits
		slow, syncs int  // how many syncs are slow, and how many there are
		waits       int  // during how many of them a program cannot commit
		behind      bool // a reader holds back more pages than EmptyLog moves
	}{
		{"a fast disk", usual, 0, 2, 1, false},
		{"a disk that was busy", usual, 2, 4, 1, false},
		{"a disk that is always slow", usual, 100, mostRoundsToEmpty + 1, 1, false},
		{"a disk that is too slow", never, 100, mostRoundsToEmpty, 0, false},
		{"a disk that is too slow, and a log that is far too long", LogLimits{Large: 1, Wait: never.Wait, MostWait: never.MostWait}, 100, 2, 1, false},
		{"a reader that is far behind", usual, 0, 0, 0, true},
		{"a reader that is far behind, and a log that is far too long", LogLimits{Large: 1, Wait: slow, MostWait: slow}, 0, 0, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDisk(t)
			var after func()
			s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, movingFiles{diskFiles{d}, &after})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p, err := openProgram(diskFiles{d}.name())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			must(t, p, `PRAGMA wal_autocheckpoint = 0; INSERT INTO t VALUES ('one', 'x')`)
			if c.behind {
				reader, err := openProgram(diskFiles{d}.name())
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				must(t, reader, `BEGIN; SELECT count(*) FROM t`)
				must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT i, zeroblob(1000000) FROM n`, mostUnderLock/200))
			}
			must(t, p, `PRAGMA busy_timeout = 0`)
			syncs, waits := 0, 0
			var sync func()
			sync = func() {
				if syncs++; syncs <= c.slow {
					time.Sleep(slow)
				}
				if err := p.Exec(`INSERT INTO t VALUES (hex(randomblob(16)), 'x')`); errors.Is(err, sqlite3.BUSY) {
					waits++
				} else if err != nil {
					t.Error(err)
				}
				after = sync
			}
			after = sync
			e, err := s.EmptyLog(t.Context(), c.limits)
			if err != nil || e.Done != (c.waits > 0) || syncs != c.syncs || waits != c.waits {
				t.Errorf("after %d syncs instead of %d, with a wait during %d of them, got %+v and the error %v", syncs, c.syncs, waits, e, err)
			}
			if c.waits == 0 && e.Held > 0 {
				t.Errorf("the programs waited for %s, and the log is still long", e.Held)
			}
		})
	}
}

func TestLogLimits(t *testing.T) {
	limits := LogLimits{Size: 10, Large: 100, Wait: 200 * time.Millisecond, MostWait: 2 * time.Second}
	for size, want := range map[int64]time.Duration{11: limits.Wait, 100: limits.Wait, 150: 1100 * time.Millisecond, 200: limits.MostWait, 5000: limits.MostWait} {
		if got := limits.wait(size); got != want {
			t.Errorf("for a log of %d bytes, a commit waits for %s at most, want %s", size, got, want)
		}
	}
}

// The agent goes on while it empties the log, and a store that closes ends the try.
func TestUpdatesWhileTheLogIsEmptied(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	a, _, err := Examine(t.Context(), dir) // It holds the lock of the checkpoint, so the try waits.
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := s.EmptyLog(ctx, LogLimits{Wait: time.Second, MostWait: time.Second})
		ended <- err
	}()
	for s.emptying.TryLock() {
		s.emptying.Unlock()
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	if err := s.Update(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil || time.Since(start) > mostForLocks/2 {
		t.Errorf("an Update took %s, and has the error %v", time.Since(start), err)
	}
	stop()
	if err := <-ended; !errors.Is(err, context.Canceled) || time.Since(start) > mostForLocks/2 {
		t.Errorf("the try ended after %s with %v", time.Since(start), err)
	}
}

// A program keeps a write transaction open for longer than several tries. Each has a new
// connection, and only one wait of the kernel stays.
func TestTriesBesideALongTransaction(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x'); BEGIN IMMEDIATE; INSERT INTO t VALUES ('two', 'x')`)
	open := func() (n int) {
		files, err := filepath.Glob("/proc/self/fd/*")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if to, _ := os.Readlink(file); to == filepath.Join(dir, FileName+"-shm") {
				n++
			}
		}
		return n
	}
	try := func() {
		if held, done := emptyLog(t, s, 0, time.Second); done || held > 0 {
			t.Errorf("beside a transaction, the store had the lock for %s, and says %t", held, done)
		}
	}
	try()
	before := open()
	try()
	if after := open(); after != before {
		t.Errorf("the shared memory is open %d times after one try, and %d times after two", before, after)
	}
	must(t, p, `COMMIT`)
	if _, done := emptyLog(t, s, 0, time.Second); !done || logSize(t, dir) != 0 {
		t.Errorf("after the transaction, the log has %d bytes", logSize(t, dir))
	}
}
