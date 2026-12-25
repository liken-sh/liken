package store

import (
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The agent empties a file that is damaged and fills it again. So these tests
// have what looks like damage in a file that has none.

// The agent can start again while programs still write. Their commits come
// between the reads of Open.
func TestOpenWhileAProgramWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	openStore(t, dir, small)
	p := program(t, dir)
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := do(p, `INSERT INTO t VALUES ('one', 'x') ON CONFLICT DO UPDATE SET a = 'x' || random()`); err != nil {
				done <- err
				return
			}
		}
	}()
	for range 50 {
		s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
		if err != nil {
			t.Error(err)
			break
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// A release can refuse a schema that the one before it took. The programs of a
// copy that has the schema go on.
func TestACopyKeepsASchemaThatThisReleaseRefuses(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	long := small + " -- " + strings.Repeat("x", MaxSchema)
	if err := s.writer.exec(`UPDATE liken_copy SET schema = ?`, long); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSchema(t.Context(), long); err == nil {
		t.Fatal("this release takes the schema")
	}
	again, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	if n := len(changes(t, again, 0)); again.Schema().Text != long || n != 1 {
		t.Errorf("the copy has %d changes and a schema of %d bytes", n, len(again.Schema().Text))
	}
}

func TestARecordedSchemaIsNotCheckedAgainstTheRules(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, text string
		taken      bool
	}{
		{"a unique column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a UNIQUE)`, true},
		{"a key that can be null", `CREATE TABLE t(k TEXT PRIMARY KEY)`, true},
		{"no key", `CREATE TABLE t(k TEXT)`, false},
		{"no table", ` `, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := openStore(t, t.TempDir(), small)
			if err := s.writer.exec(`UPDATE liken_copy SET schema = ?`, c.text); err != nil {
				t.Fatal(err)
			}
			if _, err := storedSchema(t.Context(), s.writer); (err == nil) != c.taken || errors.Is(err, ErrDamaged) {
				t.Errorf("got the error %v", err)
			}
		})
	}
}

// Two edits that a CHECK takes can merge into a row that it refuses. The check
// of a file that comes after ErrMemory must not call that damage.
func TestARowThatACheckRefusesIsNotDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := openStore(t, t.TempDir(), `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT CHECK (a <> 'refused'))`)
	put(t, s, replica.Row{
		Key: replica.Key{Table: "t", Values: []replica.Value{str("one")}},
		Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: 3}, From: 3,
			Columns: []replica.Column{{Name: "a", Value: str("refused")}}},
	})
	if err := s.View(runOut); !errors.Is(err, ErrMemory) || errors.Is(err, ErrDamaged) {
		t.Errorf("got the error %v, want only %v", err, ErrMemory)
	}
}

// openedVFS calls opened for each connection that opens the database.
type openedVFS struct {
	vfs.VFSFilename
	opened atomic.Pointer[func()]
}

func (v *openedVFS) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if opened := v.opened.Load(); opened != nil && flags&vfs.OPEN_MAIN_DB != 0 {
		(*opened)()
	}
	return v.VFSFilename.OpenFilename(name, flags)
}

type openedFiles struct{ *dirFiles }

func (f openedFiles) name() string {
	path := url.URL{Scheme: "file", Path: f.dirFiles.path(), RawQuery: "vfs=opened"}
	return path.String()
}

// The check of a large file takes long, and the store does other work meanwhile.
func TestTheCheckAfterErrMemoryHoldsNoLock(t *testing.T) {
	oneGoroutine(t)
	v := &openedVFS{VFSFilename: vfs.Find("").(vfs.VFSFilename)}
	vfs.Register("opened", v)
	defer vfs.Unregister("opened")
	dir := t.TempDir()
	s, err := open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot}, openedFiles{&dirFiles{dir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checks, locked := 0, 0
	opened := func() {
		checks++
		if !s.writing.TryLock() {
			locked++
			return
		}
		s.writing.Unlock()
	}
	v.opened.Store(&opened)
	for range 2 {
		if err := s.Update(runOut); !errors.Is(err, ErrMemory) {
			t.Errorf("got the error %v, want %v", err, ErrMemory)
		}
	}
	if checks != 1 || locked != 0 {
		t.Errorf("checked the file %d times, %d of them with the lock held", checks, locked)
	}
}
