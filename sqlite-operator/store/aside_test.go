package store

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
)

var (
	repairSeeds = flag.Int("repair.seeds", 6, "how many files are repaired while programs commit")
	repairFrom  = flag.Int("repair.from", 0, "the first of the seeds")
	// The C library has other code for the locks. Such a program gets the path of the
	// database, inserts rows with keys of its own into t, and prints each key after
	// SQLite confirmed it. It ends when its standard input does.
	repairWriter = flag.String("repair.writer", "", "a program with another SQLite that commits during the repairs, for a run by hand")
)

// writers commit all the time, each with a connection of its own.
type writers struct {
	sync.WaitGroup
	stop      atomic.Bool
	commits   atomic.Int64
	other     atomic.Int64 // the commits of the other program
	end       []func() error
	mu        sync.Mutex
	confirmed map[string]bool // the keys that SQLite said yes to
	refused   map[string]int
}

func (w *writers) start(t *testing.T, name, dir string, settings string) {
	open := func() *sqlite3.Conn {
		p := program(t, dir)
		must(t, p, settings)
		return p
	}
	p := open()
	w.Go(func() {
		for i := 0; !w.stop.Load(); i++ {
			key := fmt.Sprint(name, " ", i)
			err := p.Exec(`INSERT INTO t VALUES ('` + key + `', hex(randomblob(300)))`)
			w.mu.Lock()
			if err == nil {
				w.confirmed[key] = true
			} else {
				w.refused[err.Error()]++
			}
			w.mu.Unlock()
			w.commits.Add(1)
			runtime.Gosched() // On one CPU, nobody else would see the lock free.
		}
	})
}

// startOther runs the program of -repair.writer.
func (w *writers) startOther(t *testing.T, dir string) {
	cmd := exec.Command(*repairWriter, dir+"/"+FileName)
	cmd.Stderr = os.Stderr
	in, inErr := cmd.StdinPipe()
	out, outErr := cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr, cmd.Start()); err != nil {
		t.Fatal(err)
	}
	w.end = append(w.end, in.Close)
	started := make(chan struct{})
	w.Go(func() {
		lines := bufio.NewScanner(out)
		for n := 0; lines.Scan(); n++ {
			if n == 0 {
				close(started)
			}
			w.mu.Lock()
			w.confirmed[lines.Text()] = true
			w.mu.Unlock()
			w.other.Add(1)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("the other program: %v", err)
		}
	})
	<-started
}

func (w *writers) finish() {
	if w.stop.Swap(true) {
		return
	}
	for _, end := range w.end {
		end()
	}
	w.Wait()
}

// wait is until n more commits ended.
func (w *writers) wait(n int64) {
	for until := w.commits.Load() + n; w.commits.Load() < until; {
		time.Sleep(100 * time.Microsecond)
	}
}

// Programs commit through the whole repair. Each commit that SQLite confirmed is in
// the refilled copy or in the kept file, and no program sees a database without its
// tables.
func TestNoCommitIsLostDuringARepair(t *testing.T) {
	t.Parallel()
	for seed := *repairFrom; seed < *repairFrom+*repairSeeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(uint64(seed), 7))
			dir, aside := t.TempDir(), t.TempDir()
			s := opened(t, dir)
			w := &writers{confirmed: map[string]bool{}, refused: map[string]int{}}
			defer w.finish()
			must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000) INSERT INTO t SELECT 'old ' || i, hex(randomblob(50)) FROM n`)
			sealAll(t, s)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			w.start(t, "a", dir, ``)
			w.start(t, "b", dir, `PRAGMA wal_autocheckpoint = 3`)
			w.start(t, "c", dir, `PRAGMA wal_autocheckpoint = 0`)
			if *repairWriter != "" {
				w.startOther(t, dir)
			}
			w.wait(int64(r.IntN(60)))
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if seed%2 == 0 {
				breakFile(t, dir, 0, testPage)
			}
			w.wait(int64(r.IntN(30)))
			held, err := SetAside(t.Context(), dir, aside)
			if err != nil {
				t.Fatal(err)
			}
			w.wait(int64(r.IntN(100)))
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), held); err != nil {
				t.Fatal(err)
			}
			w.wait(int64(r.IntN(60)))
			again, err := Open(t.Context(), Options{Dir: dir, BootID: "boot"})
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			found, err := Salvage(t.Context(), aside, again)
			if err != nil {
				t.Fatal(err)
			}
			w.finish()
			got := map[string]bool{}
			if err := each(program(t, dir), func(row *sqlite3.Stmt) error { got[row.ColumnText(0)] = true; return nil }, `SELECT k FROM t`); err != nil {
				t.Fatal(err)
			}
			var lost []string
			for key := range w.confirmed {
				if !got[key] {
					lost = append(lost, key)
				}
			}
			t.Logf("%d confirmed, %d of them of the other program, %d rows from the kept file, refused %v, problems %q", len(w.confirmed), w.other.Load(), found.Rows, w.refused, found.Problems)
			if len(lost) > 0 {
				t.Errorf("%d commits are lost: %q", len(lost), lost)
			}
			for refusal := range w.refused {
				if strings.Contains(refusal, "no such table") {
					t.Errorf("a program saw an empty database: %s", refusal)
				}
			}
			if err := again.Check(); err != nil {
				t.Error(err)
			}
			checkShadow(t, program(t, dir))
		})
	}
}

// The log of the file goes on, or starts again, or was damaged, while the kept copy
// waits. The last commit is always in the copy.
func TestTheKeptLogGetsTheLastCommits(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const more = `INSERT INTO t VALUES ('more', 'x'); UPDATE t SET a = 'last' WHERE k = 'one'`
	for _, c := range []struct {
		name string
		// before runs before SetAside, and leaves the log in some state.
		before func(t *testing.T, p *sqlite3.Conn, dir string)
		broken bool // whether a part of the log is lost, so a new edit has no proof
	}{
		{"it goes on", func(*testing.T, *sqlite3.Conn, string) {}, false},
		{"it is empty", func(t *testing.T, p *sqlite3.Conn, _ string) { must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`) }, false},
		{"it starts again", func(t *testing.T, p *sqlite3.Conn, _ string) { must(t, p, `PRAGMA wal_checkpoint(PASSIVE)`) }, false},
		{"it starts again, and an older one is behind it", func(t *testing.T, p *sqlite3.Conn, _ string) {
			must(t, p, `UPDATE t SET a = hex(randomblob(9000)) WHERE k = 'two'; PRAGMA wal_checkpoint(PASSIVE); UPDATE t SET a = 'short' WHERE k = 'two'; PRAGMA wal_checkpoint(PASSIVE)`)
		}, false},
		{"it has a damaged frame", func(t *testing.T, _ *sqlite3.Conn, dir string) { breakLog(t, dir, frameAt(1)-100) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('one', 'x'); INSERT INTO t VALUES ('two', 'x')`)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			c.before(t, p, dir)
			a, err := SetAside(t.Context(), dir, aside)
			if err != nil {
				t.Fatal(err)
			}
			must(t, p, more)
			if err := os.Rename(aside, aside+" kept"); err != nil {
				t.Fatal(err)
			}
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a); err != nil {
				t.Fatal(err)
			}
			into := t.TempDir()
			found, err := Salvage(t.Context(), aside+" kept", openStore(t, into, small))
			if err != nil {
				t.Fatal(err)
			}
			if c.broken {
				if len(found.Problems) == 0 {
					t.Errorf("nothing says that the log was damaged: %+v", found)
				}
				return
			}
			if n := count(t, program(t, into), `SELECT count(*) FROM t WHERE k = 'more' OR k = 'one' AND a = 'last' OR k = 'two'`); n != 3 || len(found.Problems) > 0 {
				t.Errorf("%d of 3 rows came back: %+v", n, found)
			}
		})
	}
}

// Nobody has the file open, so the next program begins at the damaged frame, and
// its commits go over the damage and the frames after it. The kept copy still says
// that the log was damaged, and still has those frames, which only a person can read.
func TestTheKeptLogStaysDamaged(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	broken, _ := brokenCopy(t, small, true)
	dir, aside := asAfterAPowerCut(t, broken), t.TempDir()
	a, err := SetAside(t.Context(), dir, aside)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(aside, FileName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	hidden := first[frameAt(a.to.frames):]
	if len(hidden) < 2*testFrame {
		t.Fatalf("only %d bytes are after the damage, so this tests nothing", len(hidden))
	}
	must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, hex(randomblob(50)) FROM n`)
	if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a); err != nil {
		t.Fatal(err)
	}
	last, err := os.ReadFile(filepath.Join(aside, FileName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(last, hidden) {
		t.Error("the kept log lost the frames after the damage")
	}
	found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
	if err != nil || found.Doubtful != 301 || len(found.Problems) == 0 {
		t.Errorf("got %+v and the error %v", found, err)
	}
}

// The disk fails while the refill adds the last commits to the kept log, or their
// frames are damaged. The file then keeps everything, and the next attempt works.
func TestTheLastCommitsCannotBeKept(t *testing.T) {
	oneGoroutine(t)
	none := func(string, string) func() { return func() {} }
	fails := func(op string, kept bool) func(string, string) func() {
		return func(dir, aside string) func() {
			if kept {
				dir = aside
			}
			return FailIO(func(o, path string, _ int64) bool { return o == op && path == filepath.Join(dir, FileName+"-wal") })
		}
	}
	for _, c := range []struct {
		name string
		bad  func(dir, aside string) (end func())
		then func(t *testing.T, dir string)
		want error
	}{
		{"the log cannot be read", fails("read", false), nil, nil},
		{"the copy cannot be written", fails("write", true), nil, nil},
		{"the copy is not on the disk", fails("sync", true), nil, nil},
		{"a new frame is damaged", none, func(t *testing.T, dir string) { breakLog(t, dir, frameAt(2)+100) }, ErrChangedSince},
		{"the log has another header", none, func(t *testing.T, dir string) { breakLog(t, dir, 17) }, ErrChangedSince},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			if err := opened(t, dir).Close(); err != nil {
				t.Fatal(err)
			}
			p := program(t, dir)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('one', 'x')`)
			first, err := SetAside(t.Context(), dir, aside)
			if err != nil {
				t.Fatal(err)
			}
			must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
			if c.then != nil {
				first.from.frames = min(first.from.frames, 2)
				c.then(t, dir)
			}
			end := c.bad(dir, aside)
			err = Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), first)
			end()
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("the refill gave the error %v", err)
			}
			if n := count(t, p, `SELECT count(*) FROM t`); n != 2 {
				t.Errorf("the file has %d of 2 rows", n)
			}
			again, err := SetAside(t.Context(), dir, aside)
			if err != nil {
				t.Fatal(err)
			}
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), again); err != nil {
				t.Fatal(err)
			}
			if n := count(t, p, `SELECT count(*) FROM t`); n != 0 {
				t.Errorf("the refilled file has %d rows", n)
			}
		})
	}
}

// Only one can repair a file at a time, and nobody waits after its context ended.
func TestTwoRepairsOfOneFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := opened(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	first, err := SetAside(t.Context(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := SetAside(ctx, dir, t.TempDir()); !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the second one gave the error %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := setAside(t.Context(), dir, t.TempDir()); err != nil {
		t.Error(err)
	}
}
