package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// asAfterAPowerCut copies the two files without the shared memory, so the next one
// that opens them finds the end of the log in the file.
func asAfterAPowerCut(t *testing.T, dir string) string {
	t.Helper()
	to := t.TempDir()
	for name, data := range contents(t, dir) {
		if name != FileName+"-shm" {
			if err := os.WriteFile(filepath.Join(to, name), []byte(data), 0o666); err != nil {
				t.Fatal(err)
			}
		}
	}
	return to
}

func breakLog(t *testing.T, dir string, at int64) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, FileName+"-wal"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("?"), at); err != nil {
		t.Fatal(err)
	}
}

// brokenCopy has no Store open, and a program that has the file open. Its first
// page is gone, or a frame of its log.
func brokenCopy(t *testing.T, schema string, log bool) (dir string, holder *sqlite3.Conn) {
	t.Helper()
	dir = t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, schema), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	holder = program(t, dir)
	must(t, holder, `INSERT INTO t(k, a) VALUES ('old', 'x'); PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t(k, a) VALUES ('newer', 'x')`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if log {
		breakLog(t, dir, frameAt(1)-100)
	} else {
		breakFile(t, dir, 0, testPage)
	}
	return dir, holder
}

// A program looks at each write of the refill. It never sees a database without its
// tables, because it could make them again and write into them.
func TestNoProgramSeesAnEmptyDatabase(t *testing.T) {
	oneGoroutine(t)
	dir, holder := brokenCopy(t, small, false)
	looks := 0
	end := FailIO(func(op, path string, _ int64) bool {
		if op != "read" && filepath.Dir(path) == dir {
			looks++
			if err := holder.Exec(`SELECT count(*) FROM t`); err != nil {
				t.Errorf("at write %d, the program got the error %v", looks, err)
			}
		}
		return false
	})
	defer end()
	if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), nil); err != nil || looks < 10 {
		t.Errorf("after %d looks, got the error %v", looks, err)
	}
}

// The disk does not give some blocks of the old contents, until somebody writes them.
func TestRefillOverBadBlocks(t *testing.T) {
	oneGoroutine(t)
	for name, bad := range map[string]map[string]int64{
		"the first page":      {FileName: 0},
		"a later page":        {FileName: 3},
		"the log":             {FileName + "-wal": 0},
		"a frame of the log":  {FileName + "-wal": 1},
		"a page and the log":  {FileName: 2, FileName + "-wal": 1},
		"nothing of the disk": nil,
	} {
		t.Run(name, func(t *testing.T) {
			dir, holder := brokenCopy(t, small, true)
			if err := holder.Close(); err != nil {
				t.Fatal(err)
			}
			tried, written := map[string]bool{}, map[string]bool{}
			end := FailIO(func(op, path string, at int64) bool {
				name := filepath.Base(path)
				if block, ok := bad[name]; filepath.Dir(path) != dir || !ok || at != block*blockSize {
					return false
				}
				if op == "read" {
					return !written[name]
				}
				// The kernel reads the rest of a block before it writes a part.
				first := !written[name] && !tried[name] && name != FileName
				tried[name], written[name] = true, !first
				return first
			})
			defer end()
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), nil); err != nil {
				t.Fatal(err)
			}
			if size, err := Look(dir); err != nil || size.Log != 0 {
				t.Errorf("the log has %d bytes, and the error is %v", size.Log, err)
			}
			must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
		})
	}
}

// Whoever opens a log after a power cut reads up to the first damaged frame. What
// programs commit after the refill must not be behind it.
func TestACommitAfterARefillSurvivesAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, holder := brokenCopy(t, small, true)
	if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), nil); err != nil {
		t.Fatal(err)
	}
	must(t, holder, `INSERT INTO t VALUES ('after', 'x')`)
	if n := count(t, program(t, asAfterAPowerCut(t, dir)), `SELECT count(*) FROM t WHERE k = 'after'`); n != 1 {
		t.Error("the commit is gone")
	}
}

// A program that reads keeps the log in use. The refill does not wait for it long.
func TestARefillNextToALongRead(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, holder := brokenCopy(t, small, true)
	must(t, holder, `BEGIN; SELECT count(*) FROM sqlite_schema`)
	if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), nil); err != nil {
		t.Error(err)
	}
	must(t, holder, `COMMIT; INSERT INTO t VALUES ('after', 'x')`)
}

// SQLite knows a schema by its number. A program can have a statement for tables
// that were in other places of the file.
func TestARefillWithAnotherSchema(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const more = `CREATE TABLE a (k TEXT NOT NULL PRIMARY KEY, a TEXT); CREATE TABLE b (k TEXT NOT NULL PRIMARY KEY, a TEXT); ` + small
	dir, holder := brokenCopy(t, small, false)
	for _, schema := range []string{small, more} {
		from := t.TempDir()
		s := openStore(t, from, schema)
		must(t, program(t, from), `INSERT INTO t(k, a) VALUES ('new', 'x')`)
		breakFile(t, dir, 0, testPage)
		if err := Refill(t.Context(), dir, "boot", s, nil); err != nil {
			t.Fatal(err)
		}
		if n := count(t, holder, `SELECT count(*) FROM t WHERE k = 'new'`); n != 1 {
			t.Fatalf("the program sees %d new rows", n)
		}
	}
}

// Somebody replaces the file in spite of the locks.
func TestAFileThatChangedSinceItWasCopied(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, change := range map[string]func(dir string) error{
		"another file": func(dir string) error {
			path := filepath.Join(dir, FileName)
			data, err := os.ReadFile(path)
			return errors.Join(err, os.Remove(path), os.WriteFile(path, data, 0o666))
		},
		"other contents": func(dir string) error {
			f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_RDWR, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteAt([]byte("other"), 5*testPage)
			return errors.Join(err, f.Close())
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := brokenCopy(t, small, false)
			a, err := SetAside(t.Context(), dir, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := change(dir); err != nil {
				t.Fatal(err)
			}
			before := contents(t, dir)[FileName]
			if err := Refill(t.Context(), dir, "boot", openStore(t, t.TempDir(), small), a); !errors.Is(err, ErrChangedSince) && !errors.Is(err, ErrReplaced) {
				t.Errorf("got the error %v", err)
			}
			if contents(t, dir)[FileName] != before {
				t.Error("the refill changed the file")
			}
		})
	}
}
