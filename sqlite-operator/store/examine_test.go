package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// A program commits again and again, with pauses. The agent examines the file and refills it until no
// commit came between the two. Then every commit was in the file when the agent read
// it, or it is in the new one.
func TestNoCommitIsLostAfterExamine(t *testing.T) {
	dir := t.TempDir()
	if err := opened(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan int)
	go func() {
		n := 0
		defer func() { done <- n }()
		p, err := openProgram(filepath.Join(dir, FileName))
		if err != nil {
			t.Error(err)
			return
		}
		defer p.Close()
		if err := p.BusyTimeout(10 * time.Second); err != nil {
			t.Error(err)
		}
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := p.Exec(fmt.Sprintf(`INSERT INTO t VALUES ('key%d', 'x')`, n)); err != nil {
				t.Error(err)
				return
			}
			n++
			time.Sleep(time.Duration(n%5) * 40 * time.Millisecond)
		}
	}()
	changed, before := 0, 0
	for refills, start := 0, time.Now(); refills < 8; {
		a, found, err := Examine(t.Context(), dir)
		if err == nil {
			time.Sleep(time.Duration(changed%4) * 30 * time.Millisecond)
			err = Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a)
		}
		switch {
		case err == nil:
			refills++
			before += found.Rows
		case errors.Is(err, ErrChangedSince) && time.Since(start) < 30*time.Second:
			changed++
		default:
			close(stop)
			<-done
			t.Fatal(err)
		}
	}
	close(stop)
	all := <-done
	after := int(count(t, program(t, dir), `SELECT count(*) FROM t`))
	if before+after != all {
		t.Errorf("%d commits, and %d of them were found and %d are in the new file", all, before, after)
	}
	t.Logf("%d commits ended an attempt, of %d", changed, all)
}

func TestACommitAfterExamineEndsTheRefill(t *testing.T) {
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
