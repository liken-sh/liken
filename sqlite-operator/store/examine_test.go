package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A program commits beside an agent that examines the file and refills it. When a commit comes
// between the two, the refill refuses. So every commit was in the file when the agent read it,
// or it is in the new one.
func TestNoCommitIsLostAfterExamine(t *testing.T) {
	dir := t.TempDir()
	if err := opened(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	all, before, changed := 0, 0, 0
	commit := func() {
		if err := p.Exec(fmt.Sprintf(`INSERT INTO t VALUES ('key%d', 'x')`, all)); err != nil {
			t.Error(err)
		}
		all++
	}
	// Each fourth attempt has no commit beside it, so the test ends on a slow machine too. One
	// has a commit between the two steps, and in the others they come at any moment.
	for refills, attempt := 0, 0; refills < 8; attempt++ {
		commits := sync.WaitGroup{}
		if attempt%4 > 1 {
			commits.Go(func() {
				for n := range 3 {
					time.Sleep(time.Duration((attempt*7+n*13)%40) * time.Millisecond)
					commit()
				}
			})
		}
		a, found, err := Examine(t.Context(), dir)
		if attempt%4 == 1 {
			commit()
		}
		if err == nil {
			err = Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a)
		}
		commits.Wait()
		switch {
		case err == nil:
			refills++
			before += found.Rows
		case errors.Is(err, ErrChangedSince):
			changed++
		default:
			t.Fatal(err)
		}
	}
	after := int(count(t, program(t, dir), `SELECT count(*) FROM t`))
	if before+after != all || changed == 0 {
		t.Errorf("%d commits, and %d of them were found and %d are in the new file, after %d attempts that a commit ended", all, before, after, changed)
	}
}

func TestACommitAfterExamineEndsTheRefill(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ name, before string }{
		{"the log goes on", `INSERT INTO t VALUES ('one', 'x')`},
		{"the log starts again", `INSERT INTO t VALUES ('one', 'x'); PRAGMA wal_checkpoint(PASSIVE)`},
		{"the log is empty", `INSERT INTO t VALUES ('one', 'x'); PRAGMA wal_checkpoint(TRUNCATE)`},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := opened(t, dir).Close(); err != nil {
				t.Fatal(err)
			}
			p := program(t, dir)
			must(t, p, c.before)
			a, found, err := Examine(t.Context(), dir)
			if err != nil || !found.ContentsKnown || found.Rows != 1 {
				t.Fatalf("got %+v and the error %v", found, err)
			}
			must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a); !errors.Is(err, ErrChangedSince) {
				t.Errorf("the refill gave the error %v", err)
			}
			if n := count(t, p, `SELECT count(*) FROM t`); n != 2 {
				t.Errorf("the file has %d of 2 rows", n)
			}
			if a, _, err = Examine(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a); err != nil {
				t.Fatal(err)
			}
			if n := count(t, p, `SELECT count(*) FROM t`); n != 0 {
				t.Errorf("the refilled file has %d rows", n)
			}
		})
	}
}

// The disk does not give a block, so the file proves nothing, and nobody holds its
// locks afterwards.
func TestExamineOverABadBlock(t *testing.T) {
	oneGoroutine(t)
	dir := t.TempDir()
	if err := opened(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
	end := FailIO(func(op, path string, at int64) bool {
		return op == "read" && filepath.Base(path) == FileName && at == 3*blockSize
	})
	a, found, err := Examine(t.Context(), dir)
	end()
	if !errors.Is(err, ErrPartlyRead) || a != nil || found.ContentsKnown || found.Unreadable != (Unreadable{Database: blockSize}) {
		t.Errorf("got %+v and the error %v", found, err)
	}
	must(t, p, `INSERT INTO t VALUES ('one', 'x'); PRAGMA wal_checkpoint(TRUNCATE)`)
	if n := count(t, p, `SELECT count(*) FROM t`); n != 1 {
		t.Errorf("the file has %d rows", n)
	}
}
