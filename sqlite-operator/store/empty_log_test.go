package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/sys/unix"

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
	e, err := s.EmptyLog(t.Context(), LogLimits{Size: most, Large: 1 << 40, Wait: limit, MostWait: limit, MostSync: time.Minute})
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
	for _, large := range []int64{1 << 40, 1} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*shortTurn)
		e, err := s.EmptyLog(ctx, LogLimits{Large: large, Wait: time.Minute, MostWait: time.Minute, MostSync: shortTurn / 2})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || e.Done || e.Held > 0 || logSize(t, dir) != before {
			t.Errorf("over %d bytes, got %+v and the error %v, and the log has %d bytes instead of %d", large, e, err, logSize(t, dir), before)
		}
	}
}

// A large log gets longer beside reads that overlap, so the programs that write wait for them.
// The first read is there before the lock. The second one begins under it, when the first one
// still keeps pages in the log, and ends some time after every page is in the database. A read
// that goes on for longer than the wait makes the programs wait once.
func TestEmptyLogBesideReadsThatOverlap(t *testing.T) {
	for _, c := range []struct {
		name  string
		wait  time.Duration
		stays bool
	}{
		{"they end", time.Minute, false},
		{"one stays", 50 * time.Millisecond, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			var after func()
			s, err := open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot}, movingFiles{&dirFiles{dir: dir}, &after})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if e, err := s.EmptyLog(t.Context(), LogLimits{Wait: time.Minute, MostSync: time.Minute}); err != nil || !e.Done {
				t.Fatalf("emptying a short log gave %+v and the error %v", e, err)
			}
			first, second, look := program(t, dir), program(t, dir), program(t, dir)
			must(t, first, `BEGIN; SELECT count(*) FROM t`)
			must(t, program(t, dir), `PRAGMA wal_autocheckpoint = 0; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 400) INSERT INTO t SELECT i, randomblob(100000) FROM n`)
			ctx, stop := context.WithCancel(t.Context())
			reads := sync.WaitGroup{}
			defer reads.Wait()
			defer stop()
			run := func(c *sqlite3.Conn, sql string) {
				if err := c.Exec(sql); err != nil {
					t.Error(err)
				}
			}
			if !c.stays {
				after = func() {
					reads.Go(func() { time.Sleep(100 * time.Millisecond); run(second, `COMMIT`) })
				}
				reads.Go(func() {
					for free := true; free && ctx.Err() == nil; time.Sleep(time.Millisecond) {
						var err error
						if free, err = (&conn{c: look}).nobodyWrites(); err != nil {
							t.Error(err)
						}
					}
					run(second, `BEGIN; SELECT count(*) FROM t`)
					run(first, `COMMIT`)
				})
			}
			limits := LogLimits{Large: 1 << 20, Wait: 20 * time.Millisecond, MostWait: c.wait, MostSync: 2 * time.Minute, Share: 10}
			for try := range 3 {
				e, err := s.EmptyLog(t.Context(), limits)
				if err != nil || e.Done == c.stays || (e.Held > 0) != (try == 0) || c.stays && e.Pause < 10*e.Held {
					t.Errorf("try %d gave %+v and the error %v", try, e, err)
				}
			}
			if size := logSize(t, dir); (size > 0) != c.stays {
				t.Errorf("the log has %d bytes", size)
			}
		})
	}
}

// movingFiles runs a program between the sync of EmptyLog and its lock.
type movingFiles struct {
	files
	afterSync *func()
}

func (f movingFiles) again() (sync, done func() error, err error) {
	return f.sync, func() error { return nil }, nil
}

func (f movingFiles) sync() error {
	err := f.files.sync()
	if do := *f.afterSync; do != nil {
		*f.afterSync = nil
		do()
	}
	return err
}

// The store syncs, a program with synchronous=OFF moves the last pages into the database and
// syncs nothing, and then the store gets the lock. The edits are on the disk only in the log,
// and the store promised them. In every other round, one of them came after the first sync.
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
	start, promises, pairs := len(d.log), []promise{}, int64(0)
	commit := func() {
		pairs++
		must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('a%d', '%d'), ('b%d', hex(randomblob(900)))`, pairs, pairs, pairs))
		if err := s.Sync(); err != nil {
			t.Fatal(err)
		}
		promises = append(promises, promise{len(d.log), pairs})
	}
	for n := range 8 {
		must(t, reader, `BEGIN; SELECT count(*) FROM t`)
		commit()
		after = func() { must(t, reader, `COMMIT`); must(t, p, `PRAGMA wal_checkpoint(PASSIVE)`) }
		if n%2 == 0 {
			must(t, reader, `COMMIT`)
			after = func() { commit(); must(t, p, `PRAGMA wal_checkpoint(PASSIVE)`) }
		}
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
		if _, err := s.EmptyLog(context.Background(), LogLimits{Wait: 50 * time.Millisecond, MostWait: 50 * time.Millisecond, MostSync: time.Second}); err != nil {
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
			if commits++; logSize(t, dir) < 20*testFrame {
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
// log is far too long. The clock is the one of synctest, and the disk is in memory, so a
// sync takes exactly as long as the case says, on a busy machine too.
func TestEmptyLogOnASlowDisk(t *testing.T) {
	const slow = 100 * time.Millisecond
	limits := func(large int64, wait, mostSync time.Duration) LogLimits {
		return LogLimits{Large: large, Wait: wait, MostWait: wait, MostSync: mostSync, Share: 10}
	}
	const never = 1 << 40
	for _, c := range []struct {
		name        string
		limits      LogLimits
		slow, syncs int // how many syncs are slow, and how many there are
		waits       int // during how many of them a program cannot commit
		done        bool
		program     string // what else a program does: it is quiet, it writes much, it has only a turn, it writes much during one sync, it reads, or it holds back many pages
	}{
		{"a fast disk", limits(never, 3*slow/2, time.Minute), 0, 2, 1, true, ""},
		{"a slow disk", limits(never, 3*slow/2, time.Minute), 100, 2, 1, true, ""},
		{"a disk that was too slow", limits(never, slow/2, time.Minute), 3, 5, 1, true, ""},
		{"a disk that is too slow, and nobody writes", limits(never, slow/2, time.Minute), 100, 1, 0, true, "quiet"},
		{"a disk that is too slow, and a log that is far too long", limits(1, slow/2, time.Minute), 100, 2, 1, true, ""},
		{"a disk that is too slow until the log is far too long", limits(280_000, slow/2, time.Minute), 100, 4, 1, true, "fast"},
		{"a sync that does not end in time", limits(1, slow/2, slow/2), 2, 3, 1, true, ""},
		{"syncs that do not end in time, and a log that grows", limits(1, slow/2, slow/2), 8, 9, 1, true, "fast"},
		{"a sync that takes longer than a turn", limits(1, slow/2, time.Minute), 100, 1, 1, true, "turn"},
		{"a log that gets far too long during a slow sync", limits(300_000, slow/2, time.Minute), 1, 2, 2, true, "grows"},
		{"a reader that stays during a slow sync", limits(1, slow/2, time.Minute), 100, 1, 1, false, "reads"},
		{"a reader that is far behind", limits(never, slow, time.Minute), 0, 0, 0, false, "behind"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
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
				if c.program == "behind" || c.program == "reads" {
					must(t, reader, `BEGIN; SELECT count(*) FROM t`)
				}
				must(t, p, `PRAGMA wal_autocheckpoint = 0; INSERT INTO t VALUES ('one', 'x')`)
				slow := slow
				if c.program == "reads" || c.program == "turn" || c.program == "grows" {
					slow = 2 * shortTurn // The programs wait before its end.
				}
				if c.program == "behind" {
					must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT i, zeroblob(1000000) FROM n`, mostUnderLock/200))
				}
				must(t, p, `PRAGMA busy_timeout = 0`)
				syncs, waits := 0, 0
				var sync func()
				sync = func() {
					if c.program == "grows" && syncs == 0 {
						must(t, p, `INSERT INTO t VALUES ('large', '`+strings.Repeat("x", 500_000)+`')`)
					}
					if syncs++; syncs <= c.slow {
						time.Sleep(slow)
					} else {
						time.Sleep(time.Millisecond) // So the store has the lock before the end of a sync, if it asks for it.
					}
					value := "x"
					if c.program == "fast" {
						value = strings.Repeat("x", min(90_000*syncs, 1_000_000)) // SQLite uses the log again for less
					}
					if c.program == "quiet" {
						// Nothing is new, and the disk has everything after this sync.
					} else if err := p.Exec(`INSERT INTO t VALUES (hex(randomblob(16)), '` + value + `')`); errors.Is(err, sqlite3.BUSY) {
						waits++
					} else if err != nil {
						t.Error(err)
					}
					after = sync
				}
				after = sync
				held, longest := 0, time.Duration(0)
				c.limits.Held = func(took time.Duration) { held, longest = held+1, max(longest, took) }
				e, err := s.EmptyLog(t.Context(), c.limits)
				if longest != e.Held || c.name == "a sync that does not end in time" && held < 2 {
					t.Errorf("%d waits were reported, the longest with %s, want %s", held, longest, e.Held)
				}
				if err != nil || e.Done != c.done || syncs != c.syncs || waits != c.waits {
					t.Errorf("after %d syncs instead of %d, with a wait during %d of them, got %+v and the error %v", syncs, c.syncs, waits, e, err)
				}
				if c.program == "grows" && e.Size <= c.limits.Large {
					t.Errorf("the log had %d bytes at most", e.Size)
				}
				if c.program == "reads" && e.Pause < 10*c.limits.Wait {
					t.Errorf("after a wait that did not help, the programs get %s", e.Pause)
				}
				if c.waits == 0 && e.Held > 0 || e.Held > 3*max(slow, shortTurn) {
					t.Errorf("the programs waited for %s", e.Held)
				}
			})
		})
	}
}

// SQLite syncs the database itself when it moves the last pages. The programs do not wait for
// the end of that either.
func TestSlowSyncsOfSQLite(t *testing.T) {
	const slow = 600 * time.Millisecond
	dir, syncs := t.TempDir(), atomic.Int32{}
	defer FailIO(func(op, path string, _ int64) bool {
		if op == "sync" && filepath.Base(path) == FileName && syncs.Add(-1) >= 0 {
			time.Sleep(slow)
		}
		return false
	})()
	s := openStore(t, dir, small)
	p := program(t, dir)
	ctx, stop := context.WithCancel(t.Context())
	programs := sync.WaitGroup{}
	programs.Go(func() {
		for ctx.Err() == nil {
			must(t, p, `INSERT INTO t VALUES (hex(randomblob(16)), 'x')`)
			time.Sleep(time.Millisecond)
		}
	})
	syncs.Store(5)
	waits, slows := []time.Duration{}, 0
	e, err := s.EmptyLog(t.Context(), LogLimits{Large: 1, Wait: slow / 6, MostWait: slow / 6, MostSync: slow / 3, Share: 1,
		Held: func(took time.Duration) { waits = append(waits, took) },
		Slow: func(int64) { slows++ },
	})
	stop()
	programs.Wait()
	if err != nil || !e.Done || slows != 1 || len(waits) < 2 || slices.Max(waits) > 2*slow/3 {
		t.Errorf("the programs waited for %s, and heard %d times of a slow disk: %+v, and the error %v", waits, slows, e, err)
	}
}

// While another program has the lock for checkpoints, it does not help to stop the programs. As
// soon as the store has it, it does.
func TestEmptyLogAfterAnotherCheckpoint(t *testing.T) {
	dir, slow := t.TempDir(), atomic.Bool{}
	defer FailIO(func(op, path string, _ int64) bool {
		if op == "sync" && filepath.Base(path) == FileName && slow.CompareAndSwap(true, false) {
			time.Sleep(4 * shortTurn)
		}
		return false
	})()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	memory, err := os.OpenFile(filepath.Join(dir, FileName+"-shm"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: checkpointLock, Len: 1}
	if err := unix.FcntlFlock(memory.Fd(), unix.F_OFD_SETLK, &lock); err != nil {
		t.Fatal(err)
	}
	slow.Store(true)
	const other = 2 * shortTurn
	start, first := time.Now(), time.Duration(0)
	time.AfterFunc(other, func() { memory.Close() })
	e, err := s.EmptyLog(t.Context(), LogLimits{Large: 1, Wait: time.Minute, MostWait: time.Minute, MostSync: shortTurn / 4, Held: func(took time.Duration) {
		if first == 0 {
			first = time.Since(start) - took
		}
	}})
	if err != nil || !e.Done || first < other || first > other+3*shortTurn {
		t.Errorf("the programs waited for the first time after %s: %+v, and the error %v", first, e, err)
	}
}

// A copy that closes gives the lock back at once, and starts no more syncs.
func TestEmptyLogEndsWithItsContext(t *testing.T) {
	for _, c := range []struct {
		name  string
		large int64
		sync  int // the context ends during this one
	}{
		{"before the lock", 1 << 40, 1},
		{"under the lock", 1, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, syncs := t.TempDir(), 0
			var after, sync func()
			s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, movingFiles{&dirFiles{dir: dir}, &after})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p := program(t, dir)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sync = func() {
				if syncs++; syncs == c.sync {
					cancel()
				}
				// The lock has to be free before the end of this sync.
				must(t, p, `PRAGMA busy_timeout = 2000; INSERT INTO t VALUES (hex(randomblob(16)), 'x')`)
				after = sync
			}
			if c.sync == 2 {
				after = func() { must(t, p, `INSERT INTO t VALUES ('two', 'x')`); syncs++; after = sync }
			} else {
				after = sync
			}
			must(t, p, `PRAGMA wal_autocheckpoint = 0; INSERT INTO t VALUES ('one', 'x')`)
			_, err = s.EmptyLog(ctx, LogLimits{Large: c.large, MostSync: time.Minute})
			if !errors.Is(err, context.Canceled) || syncs != c.sync {
				t.Errorf("after %d syncs, the error is %v", syncs, err)
			}
		})
	}
}

// failingSync fails once, and then says that all is well, as Linux does.
type failingSync struct {
	files
	after *int
}

var errSync = errors.New("the disk lost a page")

func (f failingSync) again() (sync, done func() error, err error) {
	return f.sync, func() error { return nil }, nil
}

func (f failingSync) sync() error {
	if *f.after--; *f.after == 0 {
		return errSync
	}
	return f.files.sync()
}

// After a sync that failed, the log can be the only place that has an edit.
func TestAFailedSyncKeepsTheLog(t *testing.T) {
	for _, failing := range []int{1, 2} {
		dir, after := t.TempDir(), 0
		s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, failingSync{&dirFiles{dir: dir}, &after})
		if err != nil {
			t.Fatal(err)
		}
		p := program(t, dir)
		must(t, p, `PRAGMA wal_autocheckpoint = 0; INSERT INTO t VALUES ('one', 'x')`)
		reader := program(t, dir)
		must(t, reader, `BEGIN; SELECT count(*) FROM t`)
		must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
		ended := sync.WaitGroup{}
		ended.Go(func() { time.Sleep(50 * time.Millisecond); reader.Exec(`COMMIT`) })
		after = failing
		e, err := s.EmptyLog(t.Context(), LogLimits{Wait: time.Minute, MostWait: time.Minute, MostSync: time.Minute})
		if size, _ := s.LogSize(); !errors.Is(err, errSync) || size == 0 {
			t.Errorf("after sync %d failed, the log has %d bytes, and the error is %v", failing, size, err)
		}
		if waited := e.Held > 0; waited != (failing == 2) { // Only the second sync has the lock.
			t.Errorf("after sync %d failed, the programs had waited for %s", failing, e.Held)
		}
		ended.Wait()
		s.Close()
	}
}

// The kernel tells an error of the disk once, so the error counts when the copy closes too.
func TestAFailedSyncWhileTheContextEnds(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer FailIO(func(op, _ string, _ int64) bool {
		if op == "sync" {
			cancel()
		}
		return op == "sync"
	})()
	_, err := s.EmptyLog(ctx, LogLimits{Large: 1, Wait: time.Minute, MostWait: time.Minute, MostSync: time.Minute})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, sqlite3.IOERR) {
		t.Errorf("the error is %v", err)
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
		_, err := s.EmptyLog(ctx, LogLimits{Wait: time.Second, MostWait: time.Second, MostSync: time.Minute})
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

// A program commits a large transaction after the last sync. All of it would have to move
// while the programs wait, so the store syncs again first. With a log that is far too long,
// it does not.
func TestManyPagesAfterTheSync(t *testing.T) {
	for _, c := range []struct {
		name  string
		large int64
		waits bool // whether a program has to wait during the second sync
	}{
		{"a usual log", 1 << 40, false},
		{"a log that is far too long", 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			var after func()
			s, err := open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot}, movingFiles{&dirFiles{dir: dir}, &after})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p := program(t, dir)
			must(t, p, `PRAGMA wal_autocheckpoint = 0; INSERT INTO t VALUES ('one', 'x')`)
			var second error
			after = func() {
				after = func() { second = p.Exec(`PRAGMA busy_timeout = 0; INSERT INTO t VALUES ('two', 'x')`) }
				must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT i, zeroblob(1000000) FROM n`, mostUnderLock/200))
			}
			e, err := s.EmptyLog(t.Context(), LogLimits{Large: c.large, Wait: time.Minute, MostWait: time.Minute, MostSync: time.Minute})
			if err != nil || !e.Done || errors.Is(second, sqlite3.BUSY) != c.waits {
				t.Errorf("got %+v and the error %v, and a commit during the second sync has the error %v", e, err, second)
			}
		})
	}
}

// The files of the copy are open until the try has ended.
func TestCloseWaitsForTheEmptiedLog(t *testing.T) {
	dir := t.TempDir()
	var after func()
	s, err := open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot}, movingFiles{&dirFiles{dir: dir}, &after})
	if err != nil {
		t.Fatal(err)
	}
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	closed := make(chan error, 1)
	after = func() {
		go func() { closed <- s.Close() }()
		time.Sleep(100 * time.Millisecond) // Close could end in this time.
	}
	if e, err := s.EmptyLog(t.Context(), LogLimits{Wait: time.Minute, MostWait: time.Minute, MostSync: time.Minute}); err != nil || !e.Done {
		t.Errorf("beside a Close, got %+v and the error %v", e, err)
	}
	if err := <-closed; err != nil {
		t.Error(err)
	}
}
