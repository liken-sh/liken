package store

import (
	"database/sql"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ncruces/go-sqlite3"
)

// entries are the ways to a copy. Each one gives the text of what it read.
func entries(t *testing.T, from *Store) map[string]func(dir string) (string, error) {
	rows := func(c *sqlite3.Conn) (string, error) {
		var all strings.Builder
		err := each(c, func(r *sqlite3.Stmt) error { all.WriteString(r.ColumnText(0) + " "); return nil }, `SELECT k FROM t`)
		return all.String(), errors.Join(err, c.Close())
	}
	return map[string]func(string) (string, error){
		"Open": func(dir string) (string, error) {
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
			if err != nil {
				return "", err
			}
			defer s.Close()
			var all strings.Builder
			return all.String(), s.reader.each(func(r *sqlite3.Stmt) error { all.WriteString(r.ColumnText(0) + " "); return nil }, `SELECT k FROM t`)
		},
		"OpenToRead": func(dir string) (string, error) {
			c, err := OpenToRead(t.Context(), dir)
			if err != nil {
				return "", err
			}
			return rows(c)
		},
		"SetAside": func(dir string) (string, error) {
			to := t.TempDir()
			if err := setAside(t.Context(), dir, to); err != nil {
				return "", err
			}
			database, err := os.ReadFile(filepath.Join(to, FileName))
			log, _ := os.ReadFile(filepath.Join(to, FileName+"-wal"))
			return string(database) + string(log), err
		},
		"Refill": func(dir string) (string, error) { return "", Refill(t.Context(), dir, testBoot, from, nil) },
		"Look":   func(dir string) (string, error) { _, err := Look(dir); return "", err },
		"Hold, for another library": func(dir string) (string, error) {
			held, err := Hold(dir)
			if err != nil {
				return "", err
			}
			defer held.Close()
			db, err := sql.Open("sqlite", "file:"+held.Name()+"?mode=ro")
			if err != nil {
				return "", err
			}
			defer db.Close()
			tx, err := db.Begin()
			if err != nil {
				return "", err
			}
			defer tx.Rollback()
			var all sql.NullString
			err = tx.QueryRow(`SELECT group_concat(k, ' ') FROM t`).Scan(&all)
			if gone := held.Verify(); gone != nil {
				return "", gone
			}
			return all.String, err
		},
	}
}

// neighbor is the copy of another Database, whose row nobody may read here.
func neighbor(t *testing.T, root string) (dir string, unchanged func()) {
	t.Helper()
	dir = filepath.Join(root, "theirs")
	openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('secret', 'x')`)
	facts := `SELECT site || ' ' || seq || ' ' || (SELECT group_concat(k || a) FROM t) FROM liken_state`
	read := func() (text string) {
		if err := each(p, func(r *sqlite3.Stmt) error { text = r.ColumnText(0); return nil }, facts); err != nil {
			t.Error(err)
		}
		return text
	}
	before := read()
	return dir, func() {
		t.Helper()
		if after := read(); after != before {
			t.Errorf("the other copy had %q and has %q", before, after)
		}
	}
}

// makeCopy makes a copy that no store has open.
func makeCopy(t *testing.T, dir string) {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// Root in a container can put anything in the directory of its copy. The agent
// must not follow it to another copy, and must not wait for it.
func TestAFileThatIsNoFile(t *testing.T) {
	oneGoroutine(t)
	root := t.TempDir()
	theirs, unchanged := neighbor(t, root)
	for what, put := range map[string]func(path, suffix string) error{
		"a link":                func(path, suffix string) error { return os.Symlink(filepath.Join(theirs, FileName+suffix), path) },
		"a relative link":       func(path, suffix string) error { return os.Symlink("../theirs/"+FileName+suffix, path) },
		"a link to nothing":     func(path, _ string) error { return os.Symlink(filepath.Join(theirs, "new"), path) },
		"a pipe":                func(path, _ string) error { return unix.Mkfifo(path, 0o666) },
		"a directory":           func(path, _ string) error { return os.Mkdir(path, 0o755) },
		"a link to a directory": func(path, _ string) error { return os.Symlink(theirs, path) },
	} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			for name, enter := range entries(t, openStore(t, t.TempDir(), small)) {
				if suffix == "-shm" && name == "Look" {
					continue // It says nothing about that file.
				}
				t.Run(what+" for "+FileName+suffix+", "+name, func(t *testing.T) {
					mine := filepath.Join(root, "mine")
					makeCopy(t, mine)
					defer os.RemoveAll(mine)
					path := filepath.Join(mine, FileName+suffix)
					if err := errors.Join(os.Remove(path), put(path, suffix)); err != nil {
						t.Fatal(err)
					}
					began := time.Now()
					read, err := enter(mine)
					if !errors.Is(err, ErrNotRegular) || errors.Is(err, ErrDamaged) {
						t.Errorf("got the error %v, want ErrNotRegular", err)
					}
					if strings.Contains(read, "secret") {
						t.Error("it read the other copy")
					}
					if took := time.Since(began); took > time.Second {
						t.Errorf("it took %s", took)
					}
				})
			}
		}
	}
	unchanged()
	if _, err := os.Lstat(filepath.Join(theirs, "new")); err == nil {
		t.Error("a file is behind the link to nothing")
	}
}

var swaps = flag.Int("swaps", 20, "how many times each way opens a file that is swapped meanwhile")

// The same, while the program puts the link and the file in each other's place
// all the time.
func TestAFileThatIsSwapped(t *testing.T) {
	t.Parallel()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		for name := range entries(t, nil) {
			t.Run(name+" "+FileName+suffix, func(t *testing.T) {
				root := t.TempDir()
				theirs, unchanged := neighbor(t, root)
				mine := filepath.Join(root, "mine")
				makeCopy(t, mine)
				link := filepath.Join(mine, "link")
				if err := os.Symlink(filepath.Join(theirs, FileName+suffix), link); err != nil {
					t.Fatal(err)
				}
				stop, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					for {
						select {
						case <-stop:
							return
						default:
							unix.Renameat2(unix.AT_FDCWD, link, unix.AT_FDCWD, filepath.Join(mine, FileName+suffix), unix.RENAME_EXCHANGE)
						}
					}
				}()
				enter := entries(t, openStore(t, t.TempDir(), small))[name]
				through := 0
				for range *swaps {
					read, err := enter(mine)
					if strings.Contains(read, "secret") {
						t.Fatal("it read the other copy")
					}
					if err == nil {
						through++
					}
				}
				close(stop)
				<-stopped
				unchanged()
				t.Logf("%d of %d found the file of the copy", through, *swaps)
			})
		}
	}
}

func TestLook(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	if _, err := Look(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("without a database, got the error %v", err)
	}
	if h, err := Hold(dir); !errors.Is(err, os.ErrNotExist) {
		h.Close()
		t.Errorf("without a database, Hold gave the error %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if alone, err := Look(dir); err != nil || alone.Database != 5 || alone.Log != 0 {
		t.Errorf("without a log, got %+v and the error %v", alone, err)
	}
	if err := os.Remove(filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	got, err := Look(dir)
	if err != nil {
		t.Fatal(err)
	}
	var want Sizes
	for name, size := range map[string]*int64{FileName: &want.Database, FileName + "-wal": &want.Log} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if *size = info.Size(); name == FileName {
			want.Inode = inodeOf(info)
		}
	}
	if got != want || got.Log == 0 {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAReaderWritesNothing(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, open := range map[string]func(dir string) (*sqlite3.Conn, error){
		"OpenToRead":   func(dir string) (*sqlite3.Conn, error) { return OpenToRead(t.Context(), dir) },
		"OpenReadOnly": func(dir string) (*sqlite3.Conn, error) { return OpenReadOnly(t.Context(), dir) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			makeCopy(t, dir)
			before, err := Look(dir)
			if err != nil {
				t.Fatal(err)
			}
			c, err := open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Exec(`INSERT INTO t VALUES ('one', 'x')`); !errors.Is(err, sqlite3.READONLY) {
				t.Errorf("a write gave the error %v", err)
			}
			if n := count(t, c, `SELECT count(*) FROM t`); n != 0 {
				t.Errorf("read %d rows, want none", n)
			}
			// It is the last connection, and SQLite then deletes the log.
			if err := c.Close(); err != nil {
				t.Error(err)
			}
			if after, err := Look(dir); err != nil || after != before {
				t.Errorf("the files were %+v and are %+v, %v", before, after, err)
			}
		})
	}
}

// A merge can make a row that a CHECK refuses. That is no damage.
func TestAReaderIgnoresAConstraint(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, n INTEGER CHECK (n > 0))`)
	must(t, program(t, dir), `PRAGMA ignore_check_constraints = ON; INSERT INTO t VALUES ('one', -1)`)
	c, err := OpenToRead(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := each(c, func(r *sqlite3.Stmt) error {
		if text := r.ColumnText(0); text != "ok" {
			t.Error(text)
		}
		return nil
	}, `PRAGMA integrity_check(t)`); err != nil {
		t.Fatal(err)
	}
}

// The file of a copy that is open can also be moved away for another one.
func TestALinkToTheMovedFileIsAReplacedFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	name := filepath.Join(dir, FileName)
	if err := errors.Join(os.Rename(name, name+"-moved"), os.Symlink(name+"-moved", name)); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(); !errors.Is(err, ErrReplaced) {
		t.Errorf("got the error %v, want ErrReplaced", err)
	}
}
