package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// refusedCopy has a damaged page that Open finds, and a log with a damaged frame. A
// checkpoint moved the whole log into the database before that. So the frames that
// SQLite still reads are older than the database, and the ones after the damage are
// nowhere else when the database loses its pages. No program has the files open.
func refusedCopy(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, hex(zeroblob(100)) FROM n;
		PRAGMA wal_checkpoint(TRUNCATE)`)
	for i := range 6 {
		must(t, p, fmt.Sprintf(`UPDATE t SET a = 'edit %d' WHERE k = '300'`, i))
	}
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	files := contents(t, dir)
	delete(files, FileName+"-shm")
	pages := leaves([]byte(files[FileName]), int64(count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = 't'`)))
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	dir = writeFiles(t, files)
	breakFile(t, dir, (pages[1]-1)*testPage, 60)
	breakLog(t, dir, int64(len(files[FileName+"-wal"]))/2/testFrame*testFrame+100)
	return dir
}

// lostFiles names the file whose contents are gone. Open can cut the log where SQLite
// stops, when a copy beside it has all of it.
func lostFiles(before, after map[string]string) string {
	log := FileName + "-wal"
	if after[FileName] != before[FileName] {
		return FileName
	}
	for name, contents := range after {
		if strings.HasPrefix(name, laterName) && contents == before[log] && strings.HasPrefix(contents, after[log]) {
			return ""
		}
	}
	if after[log] != before[log] {
		return log
	}
	return ""
}

// The connection of the agent is often the last one that closes. SQLite then writes
// the frames of the log before the damage over the newer pages of the database, and
// deletes the log with the frames after it. Both are what a salvage needs. So nothing
// that ends with an error does it, also when the disk fails at any read of the log.
func TestARefusedCopyKeepsItsFiles(t *testing.T) {
	oneGoroutine(t)
	refill := func(t *testing.T, dir string, a *Aside) error {
		// The new contents do not get into the log. The database can still be written.
		defer FailIO(func(op, path string, _ int64) bool {
			return op == "write" && path == filepath.Join(dir, FileName+"-wal")
		})()
		return Refill(t.Context(), dir, "boot-2", openStore(t, t.TempDir(), small), a)
	}
	for name, try := range map[string]func(t *testing.T, dir string) error{
		"Open": func(t *testing.T, dir string) error {
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: "boot-2"})
			if err == nil {
				err = s.Close()
			}
			return err
		},
		"checkFile": func(t *testing.T, dir string) error {
			f := &dirFiles{dir: dir}
			return errors.Join(f.prepare(), checkFile(t.Context(), f, maxCheckMemory), f.close())
		},
		"Refill": func(t *testing.T, dir string) error {
			a, err := SetAside(t.Context(), dir, t.TempDir())
			if err != nil {
				return err
			}
			return refill(t, dir, a)
		},
		"Refill without SetAside": func(t *testing.T, dir string) error { return refill(t, dir, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			before := contents(t, refusedCopy(t))
			for fails := 0; ; fails++ {
				dir, reads := writeFiles(t, before), 0
				end := FailIO(func(op, path string, _ int64) bool {
					if op != "read" || path != filepath.Join(dir, FileName+"-wal") {
						return false
					}
					reads++
					return reads == fails
				})
				err := try(t, dir)
				end()
				if err == nil {
					t.Errorf("no error, when the read %d of the log fails", fails)
				}
				if changed := lostFiles(before, contents(t, dir)); changed != "" {
					t.Fatalf("with a failure of the read %d of the log and the error %v, %s has other contents", fails, err, changed)
				}
				if reads < fails {
					break
				}
			}
		})
	}
}

// A copy that rests has no connection, and a program of the pod closes the last one.
// The locks of the store keep SQLite from the checkpoint and from the end of the log.
func TestAProgramThatClosesLastKeepsTheLogOfARestingCopy(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	for i := range 6 {
		must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('edit %d', 'x')`, i))
	}
	if err := s.Rest(); err != nil {
		t.Fatal(err)
	}
	breakLog(t, dir, frameAt(2)+100)
	before := contents(t, dir)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	after := contents(t, dir)
	for _, file := range []string{FileName, FileName + "-wal"} {
		if after[file] != before[file] {
			t.Errorf("%s has other contents, and %d bytes after %d", file, len(after[file]), len(before[file]))
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// Somebody makes a checkpoint of a log with a damaged frame. A program that has the
// file open knows every frame, and moves them all. After a restart, SQLite reads the
// log up to the damage, so the later edits stay in the log only. The next commits go
// over them, from the damaged frame on, and a salvage before that still finds them.
func TestACheckpointOverADamagedFrame(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name       string
		restart    bool
		checkpoint string
		commits    int
	}{
		{"the file is open", false, `PRAGMA wal_checkpoint(TRUNCATE)`, 8},
		{"after a restart", true, `PRAGMA wal_checkpoint(PASSIVE)`, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			for i := range 10 {
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('edit %d', 'x')`, i))
			}
			sealAll(t, s)
			if c.restart {
				files := contents(t, dir)
				delete(files, FileName+"-shm")
				dir = writeFiles(t, files)
			}
			breakLog(t, dir, frameAt(2)+100)
			if c.restart {
				p = program(t, dir)
				if n := count(t, p, `SELECT count(*) FROM t`); n >= 10 {
					t.Fatalf("a program sees %d edits, so this tests nothing", n)
				}
			}
			must(t, p, c.checkpoint)
			for i := range c.commits {
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('later %d', 'x')`, i))
			}
			files, new := contents(t, dir), t.TempDir()
			delete(files, FileName+"-shm")
			found, err := Salvage(t.Context(), writeFiles(t, files), openStore(t, new, small))
			if err != nil {
				t.Fatal(err)
			}
			p = program(t, new)
			if n := count(t, p, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != 10 {
				t.Errorf("%d of 10 edits from before the checkpoint came back: %+v", n, found)
			}
			if n := count(t, p, `SELECT count(*) FROM t WHERE k LIKE 'later%'`); int(n) != c.commits {
				t.Errorf("%d of %d edits from after the checkpoint came back: %+v", n, c.commits, found)
			}
		})
	}
}

// The same damage, and a program commits before the agent opens the file. The edits behind
// its commits have a checksum, so somebody committed them, and Open brings them back.
func TestOpenAfterCommitsOverADamagedFrame(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for i := range 10 {
		must(t, p, fmt.Sprintf(insertEdit, i))
	}
	sealAll(t, s)
	files := contents(t, dir)
	delete(files, FileName+"-shm")
	dir = writeFiles(t, files)
	breakLog(t, dir, frameAt(2)+100)
	p = program(t, dir)
	for i := range 3 {
		must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('later %d', 'x')`, i))
	}
	files = contents(t, dir)
	delete(files, FileName+"-shm")
	dir = writeFiles(t, files)
	s = restarted(t, dir, "boot-2")
	p = program(t, dir)
	for like, want := range map[string]int64{"edit": 10, "later": 3} {
		if n := count(t, p, `SELECT count(*) FROM t WHERE k LIKE '`+like+`%'`); n != want {
			t.Errorf("%d of %d rows %q are there, and Open says %+v", n, want, like, s.Regained())
		}
	}
	if got := s.Regained(); got == nil || got.Rows != 10 {
		t.Errorf("Open says %+v", got)
	}
}

// An agent that stops ends its context at any time, here at some read of the files. The
// next one starts again from the same files.
func TestTheEndOfTheContextKeepsTheFiles(t *testing.T) {
	for name, try := range map[string]func(ctx context.Context, dir string) error{
		"SetAside": func(ctx context.Context, dir string) error {
			a, err := SetAside(ctx, dir, t.TempDir())
			return errors.Join(err, a.Close())
		},
		"Examine": func(ctx context.Context, dir string) error {
			a, _, err := Examine(ctx, dir)
			return errors.Join(err, a.Close())
		},
		"Refill": func(ctx context.Context, dir string) error {
			return Refill(ctx, dir, "boot-2", openStore(t, t.TempDir(), small), nil)
		},
		"Open": func(ctx context.Context, dir string) error {
			_, err := Open(ctx, Options{Dir: dir, Schema: readSchema(t, small), BootID: "boot-2"})
			return err
		},
	} {
		for _, stop := range []int{0, 1, 4, 16, 64} {
			dir := refusedCopy(t)
			before := contents(t, dir)
			ctx, cancel := context.WithCancel(t.Context())
			reads := 0
			end := FailIO(func(op, path string, _ int64) bool {
				if filepath.Dir(path) == dir {
					if reads++; reads > stop {
						cancel()
					}
				}
				return false
			})
			if stop == 0 {
				cancel()
			}
			err := try(ctx, dir)
			end()
			if ctx.Err() == nil || err == nil {
				continue // It needs fewer reads, or its last one was the end.
			}
			if !errors.Is(err, context.Canceled) && !errors.Is(err, sqlite3.INTERRUPT) && !errors.Is(err, ErrDamaged) {
				t.Errorf("%s gave the error %v after %d reads", name, err, stop)
			}
			after := contents(t, dir)
			if name == "Refill" && strings.Contains(err.Error(), "checking the database file") {
				continue // The new contents are in, and only the check of them ended.
			}
			if lostFiles(before, after) != "" {
				t.Errorf("%s changed the files after %d reads, and gave the error %v", name, stop, err)
			}
			cancel()
		}
	}
	if a, _, err := Examine(t.Context(), t.TempDir()); a != nil || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Examine gave %v and the error %v for no file", a, err)
	}
}
