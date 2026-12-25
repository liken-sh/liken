package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// aFile makes a database that nobody has open, with the files of its log.
func aFile(t *testing.T, dir, sql string) {
	t.Helper()
	check(t, os.MkdirAll(dir, 0o755))
	c, err := sqlite3.Open(filepath.Join(dir, store.FileName))
	check(t, err)
	_, err = c.FileControl("main", sqlite3.FCNTL_PERSIST_WAL, true)
	check(t, err)
	check(t, c.Exec(sql+`; PRAGMA journal_mode = WAL; SELECT count(*) FROM sqlite_schema`))
	check(t, c.Close())
}

// TestAFileThatIsSwapped has root in a container, which puts the file of its copy
// and a link to another copy in each other's place all the time.
func TestAFileThatIsSwapped(t *testing.T) {
	ways := map[string]func(dir string) (table string, err error){
		"the check of an index": func(dir string) (string, error) {
			r := checkOldest(context.Background(), dir, nil, readsAtOnce)
			return r.table, r.err
		},
		"the second read": func(dir string) (table string, err error) {
			err = readAlone(context.Background(), dir, func(c *sqlite3.Conn) error {
				return texts(c, `SELECT name FROM sqlite_schema`, func(name string) bool { table = name; return true })
			})
			return table, err
		},
		"the connection of the plugin": func(dir string) (table string, err error) {
			c, err := openWAL(dir)
			if err != nil {
				return "", err
			}
			defer c.Close()
			stmt, _, err := c.Prepare(`SELECT name FROM sqlite_schema`)
			if err != nil {
				return "", err
			}
			defer stmt.Close()
			stmt.Step()
			return stmt.ColumnText(0), stmt.Err()
		},
	}
	for name, read := range ways {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			t.Run(name+" "+store.FileName+suffix, func(t *testing.T) {
				root := t.TempDir()
				mine, theirs := filepath.Join(root, "mine"), filepath.Join(root, "theirs")
				aFile(t, mine, "CREATE TABLE mine(k)")
				aFile(t, theirs, "CREATE TABLE theirs(k)")
				link, file := filepath.Join(mine, "link"), filepath.Join(mine, store.FileName+suffix)
				check(t, os.Symlink("../theirs/"+store.FileName+suffix, link))
				of := inodeOf(theirs)
				stop, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					for {
						select {
						case <-stop:
							return
						default:
							unix.Renameat2(unix.AT_FDCWD, link, unix.AT_FDCWD, file, unix.RENAME_EXCHANGE)
						}
					}
				}()
				through, others := 0, 0
				for range 200 {
					table, err := read(mine)
					if err == nil {
						through++
					}
					if table == "theirs" || inodeOf(mine) == of {
						others++
					}
				}
				close(stop)
				<-stopped
				equal(t, others, 0)
				t.Logf("%d of 200 read the file of the copy", through)
			})
		}
	}
}

// TestAFileThatIsNone has a pipe, a link, or a directory in the place of a file. No
// read waits for it.
func TestAFileThatIsNone(t *testing.T) {
	for name, put := range map[string]func(string) error{
		"a pipe":      func(path string) error { return unix.Mkfifo(path, 0o666) },
		"a directory": func(path string) error { return os.Mkdir(path, 0o755) },
		"a link":      func(path string) error { return os.Symlink("somewhere", path) },
	} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			t.Run(name+" "+store.FileName+suffix, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "mine")
				aFile(t, dir, "CREATE TABLE mine(k)")
				check(t, os.Remove(filepath.Join(dir, store.FileName+suffix)))
				check(t, put(filepath.Join(dir, store.FileName+suffix)))
				done := make(chan error, 1)
				go func() { done <- checkFile(context.Background(), dir, "PRAGMA integrity_check(1)") }()
				select {
				case err := <-done:
					equal(t, errors.Is(err, store.ErrNotRegular), true)
					equal(t, errors.Is(err, store.ErrDamaged), false)
				case <-time.After(within):
					t.Fatal("the read waits")
				}
			})
		}
	}
}
