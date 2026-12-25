package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const small = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)`

func modes(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	found := map[string]fs.FileMode{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		found[e.Name()] = info.Mode().Perm()
	}
	return found
}

// A program that cannot create files needs all three, with any umask of the
// agent, and after the agent is gone.
func TestTheFilesAreThereForEveryUser(t *testing.T) {
	oneGoroutine(t)
	defer syscall.Umask(syscall.Umask(0o077))
	dir := filepath.Join(t.TempDir(), "copies", "one")
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		got := modes(t, dir)
		for _, name := range []string{FileName, FileName + "-wal", FileName + "-shm"} {
			if got[name] != 0o666 {
				t.Errorf("%s: %s has the mode %o", when, name, got[name])
			}
		}
	}
	check("open")
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the directory is %v, %v", info.Mode(), err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	check("closed")
	c, err := openProgram(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	must(t, c, `INSERT INTO t VALUES ('one', 'x')`)
}

func reopen(t *testing.T, dir, boot string) (replica.State, bool) {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, BootID: boot})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	state, err := s.state()
	if err != nil {
		t.Fatal(err)
	}
	return state, s.HasNewSite()
}

func TestANewSite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	restore := func(t *testing.T, dir string) {
		path := filepath.Join(dir, FileName)
		data, err := os.ReadFile(path)
		if err == nil {
			err = os.WriteFile(path+".restored", data, 0o666)
		}
		if err == nil {
			err = os.Rename(path+".restored", path)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, boot string
		change     func(*testing.T, string)
		want       bool
	}{
		{"the same boot and file", testBoot, func(*testing.T, string) {}, false},
		{"another boot", "boot-2", func(*testing.T, string) {}, true},
		{"another inode", testBoot, restore, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
			before, err := s.state()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			c.change(t, dir)
			after, fresh := reopen(t, dir, c.boot)
			if fresh != c.want || (after.Site != before.Site) != c.want || after.Seq != before.Seq || after.Site <= 0 {
				t.Errorf("the state was %+v and is %+v, and the site is new: %t", before, after, fresh)
			}
			if again, fresh := reopen(t, dir, c.boot); fresh || again != after {
				t.Errorf("after one more start the state is %+v, new: %t", again, fresh)
			}
		})
	}
}

func TestOpenRefuses(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, sql, want string
		is              error
	}{
		{"a later format", `UPDATE liken_copy SET format = 9`, "has the format 9 and this version writes 1", ErrFormat},
		{"a file of another program", `CREATE TABLE other(x); DROP TABLE liken_copy`, "sqlite-operator did not make it", ErrFormat},
		{"a development build made it", `ALTER TABLE liken_state DROP COLUMN whole`, "a development build", ErrFormat},
		{"the table of the state is gone", `DROP TABLE liken_state`, "has no table liken_state", ErrFormat},
		{"an altered table", `ALTER TABLE t ADD COLUMN mine`, "does not match its schema", nil},
		{"a column less", `DROP TRIGGER liken_insert_t; DROP TRIGGER liken_update_t; DROP TRIGGER liken_move_t; DROP INDEX by_a; ALTER TABLE t DROP COLUMN a; CREATE INDEX by_a ON t(k)`, "has not run", nil},
		{"a view in the place of a table", `DROP TABLE t; CREATE VIEW t AS SELECT 1 AS k, 2 AS a`, `making table "t" again`, nil},
		{"a table in the place of an index", `DROP INDEX by_a; CREATE TABLE by_a(x)`, `making index "by_a" again`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			openStore(t, dir, small+`; CREATE INDEX by_a ON t(a)`)
			must(t, program(t, dir), c.sql)
			_, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
			if err == nil || !strings.Contains(err.Error(), c.want) || c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("got the error %v, want one with %q", err, c.want)
			}
		})
	}
}

func TestACopyNeedsADirectory(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(t.Context(), Options{Dir: file, Schema: readSchema(t, small), BootID: testBoot}); err == nil {
		s.Close()
		t.Error("a copy opened in the place of a file")
	}
}

func TestTheBootHasOneID(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	first, err := BootID()
	second, again := BootID()
	if err != nil || again != nil || first == "" || first != second {
		t.Errorf("got %q and %q, with the errors %v and %v", first, second, err, again)
	}
}

func TestANewCopyNeedsASchemaAndABoot(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, o := range []Options{{BootID: testBoot}, {Schema: readSchema(t, small)}} {
		o.Dir = t.TempDir()
		if s, err := Open(t.Context(), o); err == nil {
			s.Close()
			t.Errorf("%+v opened", o)
		}
	}
}

func TestOpenPutsBackWhatAProgramRemoved(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = small + `; CREATE INDEX by_a ON t(a)`
	for _, sql := range []string{`DROP TRIGGER liken_insert_t`, `DROP INDEX by_a`, `DROP TABLE t`} {
		t.Run(sql, func(t *testing.T) {
			dir := t.TempDir()
			openStore(t, dir, schema)
			c := program(t, dir)
			objects := `SELECT count(*) FROM sqlite_schema`
			want := count(t, c, objects)
			must(t, c, sql)
			reopen(t, dir, testBoot)
			must(t, c, `INSERT INTO t VALUES ('one', 'x')`)
			if got := count(t, c, objects); got != want {
				t.Errorf("the file defines %d objects, want %d", got, want)
			}
			checkShadow(t, c)
		})
	}
}

func TestAnOlderCounterGivesANewSite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		recorded int64
		want     bool
	}{{0, false}, {2, false}, {3, true}} {
		dir := t.TempDir()
		openStore(t, dir, small)
		must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x'), ('two', 'y')`)
		s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot, Recorded: c.recorded})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if s.HasNewSite() != c.want {
			t.Errorf("the counter is 2 and %d was recorded: new site %t", c.recorded, s.HasNewSite())
		}
	}
}

// Each change of the schema makes every program prepare its statements
// again, so a start must not cause one.
func TestAStartDoesNotChangeTheSchema(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, modelSchema)
	c := program(t, dir)
	before := count(t, c, `PRAGMA schema_version`)
	reopen(t, dir, "boot-2")
	if after := count(t, c, `PRAGMA schema_version`); after != before {
		t.Errorf("the version of the schema went from %d to %d", before, after)
	}
}

func TestApplyAddsAColumn(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c := program(t, dir)
	must(t, c, `INSERT INTO t VALUES ('one', 'x'), ('two', 'y')`)
	before := changes(t, s, 0)
	unknown := before[0].Row
	unknown.Version.Columns = []replica.Column{{Name: "b", Value: whole(6)}}
	if err := s.View(func(tx replica.Tx) error {
		if tx.Knows(unknown) {
			t.Error("the copy knows the column before the schema")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The CHECK of the new column is false for its default. SQLite would
	// refuse to add it, and the agent must not get stuck on that.
	next := readSchema(t, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT, b INTEGER NOT NULL DEFAULT 5 CHECK (b > 5)); CREATE TABLE u (k INT NOT NULL PRIMARY KEY); CREATE INDEX by_b ON t(b)`)
	if err := s.Apply(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	for i, after := range changes(t, s, 0) {
		if after.Row.Sum() != before[i].Row.Sum() {
			t.Errorf("the new column changed the row %+v to %+v", before[i].Row, after.Row)
		}
	}
	must(t, c, `UPDATE t SET b = 6 WHERE k = 'one'; INSERT INTO u VALUES (1)`)
	got := changes(t, s, 2)
	if len(got) != 2 || len(got[0].Version.Columns) != 2 || got[1].Key.Table != "u" {
		t.Errorf("got the changes %+v", got)
	}
	put(t, s, unknown)
	if err := s.Apply(t.Context(), readSchema(t, small)); err == nil {
		t.Error("a schema that removes a column was applied")
	}
	if n := count(t, c, `SELECT count(*) FROM u`); n != 1 {
		t.Errorf("after the refused schema, u has %d rows", n)
	}
}

func TestUpdateWaitsForAProgram(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, BusyLimit: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := program(t, dir)
	nothing := func(replica.Tx) error { return nil }
	must(t, c, `BEGIN IMMEDIATE`)
	if err := s.Update(nothing); !errors.Is(err, ErrBusy) {
		t.Errorf("got the error %v while a program writes", err)
	}
	must(t, c, `COMMIT`)
	if err := s.Update(nothing); err != nil {
		t.Errorf("got the error %v after the program ended", err)
	}
}

func TestAViewIsOneSnapshot(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c := program(t, dir)
	if err := s.View(func(tx replica.Tx) error {
		must(t, c, `INSERT INTO t VALUES ('one', 'x')`)
		put(t, s, replica.Row{Key: replica.Key{Table: "t", Values: []replica.Value{str("two")}}, Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 1, N: 1}}})
		state, err := tx.State()
		if state.Seq != 0 {
			t.Errorf("the view sees the counter %d", state.Seq)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := changes(t, s, 0); len(got) != 2 {
		t.Errorf("the next view sees %d rows", len(got))
	}
}
