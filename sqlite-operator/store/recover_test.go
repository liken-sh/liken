package store

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
)

var (
	salvageSeeds = flag.Uint64("salvage.seeds", 3, "how many randomly damaged files to salvage")
	salvageFrom  = flag.Uint64("salvage.from", 0, "the first seed of the damage")
)

// Whatever pages are gone, Salvage ends, and each row that it takes is one
// that was there.
func TestSalvageOfRandomDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for i := range *salvageSeeds {
		seed := *salvageFrom + i
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 1))
			w := newWreckOf(t, seed, oldRows)
			last := int64(0)
			for _, pages := range w.pages {
				last = max(last, slices.Max(pages))
			}
			for range 1 + r.IntN(40) {
				breakFile(t, w.dir, r.Int64N(last)*testPage+r.Int64N(testPage), 1+r.Int64N(testPage))
			}
			s := openStore(t, t.TempDir(), salvageSchema)
			found, err := Salvage(t.Context(), w.dir, s)
			if err != nil || found.Stopped {
				t.Fatalf("got %+v and the error %v", found, err)
			}
			t.Logf("%d of %d rows, %d seen, guessed %t", found.Rows, len(w.rows), found.Seen, found.GuessedSchema)
			for key, row := range every(t, s) {
				was, ok := w.rows[key]
				sealed := was.Version.N <= 2*oldRows
				// Nothing shows a damaged value in an unsealed row.
				if !ok || sealed && row.Sum() != was.Sum() || row.Version.Site != was.Version.Site || row.Version.N != was.Version.N {
					t.Errorf("the row came back as %+v and was %+v", row, was)
				}
			}
		})
	}
}

// With no schema and no checksum, nothing shows which table a row is from. So it does
// not come back, and with a broken log not as a doubtful row either.
func TestSalvageWithNoSchemaAndNoChecksum(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, log := range map[string]string{"no log": "", "a broken log": strings.Repeat("?", 100)} {
		t.Run(name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			if _, err := copyFile(t.Context(), filepath.Join(dir, FileName), filepath.Join(aside, FileName)); err != nil {
				t.Fatal(err)
			}
			breakFile(t, aside, 0, testPage)
			if err := os.WriteFile(filepath.Join(aside, FileName+"-wal"), []byte(log), 0o600); err != nil {
				t.Fatal(err)
			}
			found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
			if err != nil || found.Rows+found.Doubtful != 0 || found.Seen != 1 || !found.GuessedSchema {
				t.Errorf("got %+v and the error %v", found, err)
			}
			a, found, err := Examine(t.Context(), aside)
			if err = errors.Join(err, a.Close()); err != nil || found.Rows != 0 || !found.GuessedSchema || found.ContentsKnown {
				t.Errorf("Examine gave %+v and the error %v", found, err)
			}
		})
	}
}

// The tables of a schema that grew are on other pages than in a new copy.
// Salvage then finds less, and must not take the rows of one table for those
// of another.
func TestSalvageWithNoSchemaAfterItGrew(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const first = `CREATE TABLE b (k TEXT NOT NULL PRIMARY KEY, x TEXT);`
	const second = `CREATE TABLE a (k TEXT NOT NULL PRIMARY KEY, x TEXT);
CREATE TABLE b (k TEXT NOT NULL PRIMARY KEY, x TEXT);`
	dir, aside := t.TempDir(), t.TempDir()
	s := openStore(t, dir, first)
	if err := s.Apply(t.Context(), readSchema(t, second)); err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	must(t, p, `INSERT INTO a VALUES ('one', 'in a'), ('two', 'in a')`)
	must(t, p, `INSERT INTO b VALUES ('one', 'in b'), ('two', 'in b')`)
	sealAll(t, s)
	must(t, p, `UPDATE a SET x = 'edited in a'; UPDATE b SET x = 'edited in b'`)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	if _, err := copyFile(t.Context(), filepath.Join(dir, FileName), filepath.Join(aside, FileName)); err != nil {
		t.Fatal(err)
	}
	was := every(t, s)
	breakFile(t, aside, 0, testPage)
	into := openStore(t, t.TempDir(), second)
	found, err := Salvage(t.Context(), aside, into)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", found)
	for key, row := range every(t, into) {
		if row.Sum() != was[key].Sum() {
			t.Errorf("the row came back as %+v and was %+v", row, was[key])
		}
	}
}

// A row that is bad in one way and must not come back.
func TestSalvageRefusesARowThatIsNotWhole(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ name, sql string }{
		{"a sealed row with other contents", `UPDATE t SET a = 'other' WHERE k = 'sealed'`},
		{"a sealed row that is gone", `DELETE FROM t WHERE k = 'sealed'`},
		{"an unsealed row that is gone", `DELETE FROM t WHERE k = 'new'`},
		{"an unsealed row with no version", `DELETE FROM liken_sync_t WHERE k = 'new'`},
		{"an unsealed row of another site", `UPDATE liken_sync_t SET liken_site = 5 WHERE k = 'new'`},
		{"an unsealed row with a time below 0", `UPDATE liken_sync_t SET liken_at = -5 WHERE k = 'new'`},
		{"an unsealed row from the far future", `UPDATE liken_sync_t SET liken_at = liken_at * 2 WHERE k = 'new'`},
		{"an unsealed row with another counter", `UPDATE liken_sync_t SET liken_seq = 77 WHERE k = 'new'`},
		{"an unsealed row with a broken history", `UPDATE liken_sync_t SET liken_past = '5 6' WHERE k = 'new'`},
		{"an unsealed row that starts after its end", `UPDATE liken_sync_t SET liken_lo = liken_n + 1 WHERE k = 'new'`},
		{"an unsealed row that says it is deleted", `UPDATE liken_sync_t SET liken_dead = 1 WHERE k = 'new'`},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('sealed', 'x'), ('sealed too', 'x')`)
			sealAll(t, s)
			must(t, p, `INSERT INTO t VALUES ('new', 'y')`)
			must(t, s.writer.c, c.sql) // It has no triggers.
			into := openStore(t, t.TempDir(), small)
			found, err := Salvage(t.Context(), dir, into)
			if err != nil || found.Rows != 2 || found.Seen != 3 || len(changes(t, into, 0)) != 2 {
				t.Errorf("got %+v and the error %v", found, err)
			}
		})
	}
}

// A program can write to the new copy before Salvage reaches the row.
func TestSalvageMergesByTheRules(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	old, dir := t.TempDir(), t.TempDir()
	openStore(t, old, small)
	must(t, program(t, old), `INSERT INTO t VALUES ('one', 'before the damage')`)
	into := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'after it')`)
	if _, err := Salvage(t.Context(), old, into); err != nil {
		t.Fatal(err)
	}
	got := changes(t, into, 0)
	if len(got) != 1 || string(got[0].Version.Columns[0].Value.Bytes) != "after it" {
		t.Errorf("got %+v", got)
	}
	if n := count(t, program(t, dir), `SELECT count(*) FROM liken_lost WHERE contents LIKE '%before the damage%' AND reason = 'LostToLaterEdit'`); n != 1 {
		t.Errorf("the earlier edit has %d lost records", n)
	}
}

// setAside gives back the locks at once.
func setAside(ctx context.Context, dir, to string) error {
	a, err := SetAside(ctx, dir, to)
	return errors.Join(err, a.Close())
}

// The whole order, with a program that has the file open all the time.
func TestADamagedCopyRecovers(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, aside, empty := t.TempDir(), t.TempDir(), t.TempDir()
	s := openStore(t, dir, small)
	holder := program(t, dir)
	must(t, holder, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) INSERT INTO t SELECT i, hex(randomblob(50)) FROM n`)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	sealAll(t, s)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	// The log must not get the first page, so the file must not grow.
	must(t, holder, `UPDATE t SET a = 'in the log' WHERE k = '7'`)
	breakFile(t, dir, 0, testPage)
	if _, err := Open(t.Context(), Options{Dir: dir, BootID: "boot-2"}); !errors.Is(err, ErrDamaged) {
		t.Fatalf("opening the damaged file gave the error %v", err)
	}
	if err := setAside(t.Context(), dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := Refill(t.Context(), dir, "boot-2", openStore(t, empty, small), nil); err != nil {
		t.Fatal(err)
	}
	again, err := Open(t.Context(), Options{Dir: dir, BootID: "boot-2"})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	found, err := Salvage(t.Context(), aside, again)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, holder, `SELECT count(*) + sum(a = 'in the log') FROM t`); n != 3001 || found.Rows != 3000 {
		t.Errorf("the program sees %d rows after %+v", n, found)
	}
	must(t, holder, `INSERT INTO t VALUES ('later', 'y')`)
	checkShadow(t, holder)
	if err := again.Check(); err != nil {
		t.Error(err)
	}
}

// Somebody can restore the database alone.
func TestSetAsideOfADatabaseWithNoLog(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	from, dir, aside := t.TempDir(), t.TempDir(), t.TempDir()
	s := openStore(t, from, small)
	must(t, program(t, from), `INSERT INTO t VALUES ('one', 'x')`)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(contents(t, from)[FileName]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setAside(t.Context(), dir, aside); err != nil {
		t.Fatal(err)
	}
	if found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small)); err != nil || found.Rows != 1 {
		t.Errorf("got %+v and the error %v", found, err)
	}
	if err := setAside(t.Context(), t.TempDir(), aside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("without a database, got the error %v", err)
	}
	if err := setAside(t.Context(), dir, filepath.Join(dir, FileName)); err == nil {
		t.Error("a file became a directory")
	}
}

func TestSetAsideWaitsForACommit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN IMMEDIATE`)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second) // A busy machine needs a part of it before the lock.
	defer cancel()
	if err := setAside(ctx, dir, t.TempDir()); !errors.Is(err, ErrBusy) {
		t.Errorf("during a transaction, SetAside gave the error %v", err)
	}
	must(t, p, `COMMIT`)
	if err := setAside(t.Context(), dir, t.TempDir()); err != nil {
		t.Error(err)
	}
	must(t, p, `INSERT INTO t VALUES ('one', 'x')`) // SetAside let go.
}

// The context can end before SQLite made the shared memory.
func TestSetAsideWithAnEndedContext(t *testing.T) {
	t.Parallel()
	broken, _ := brokenCopy(t, small, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := setAside(ctx, asAfterAPowerCut(t, broken), t.TempDir()); !errors.Is(err, context.Canceled) && !errors.Is(err, sqlite3.INTERRUPT) {
		t.Errorf("got the error %v", err)
	}
}

// Without the locks, a checkpoint between the copies of the two files would
// leave a database without some of its pages.
func TestSetAsideWhileAProgramWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `PRAGMA wal_autocheckpoint = 5; PRAGMA synchronous = OFF; INSERT INTO t VALUES ('a', 0), ('b', 0)`)
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				stopped <- nil
				return
			default:
			}
			if err := p.Exec(fmt.Sprintf(`UPDATE t SET a = '%d'; INSERT INTO t VALUES ('%d', hex(randomblob(500)))`, i, i)); err != nil {
				stopped <- err
				return
			}
			runtime.Gosched() // On one CPU, nobody else would see the lock free.
		}
	}()
	for range 40 {
		aside := t.TempDir()
		if err := setAside(t.Context(), dir, aside); err != nil {
			t.Fatal(err)
		}
		c := program(t, aside)
		if n := count(t, c, `SELECT count(*) FROM pragma_integrity_check WHERE integrity_check <> 'ok'`); n != 0 {
			t.Fatalf("the copy has %d problems", n)
		}
		if n := count(t, c, `SELECT count(DISTINCT a) FROM t WHERE k IN ('a', 'b')`); n != 1 {
			t.Fatal("the copy has half of a commit")
		}
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}

// The agent can stop in the middle, and run Salvage again.
func TestSalvageStops(t *testing.T) {
	t.Parallel()
	w := newWreck(t)
	s := openStore(t, t.TempDir(), salvageSchema)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if found, _ := Salvage(ctx, w.dir, s); !found.Stopped {
		t.Errorf("a stopped run gave %+v", found)
	}
	if found, err := Salvage(t.Context(), w.dir, s); err != nil || found.Stopped || found.Rows != 2*oldRows {
		t.Errorf("the next run gave %+v and the error %v", found, err)
	}
}
