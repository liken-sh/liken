package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
	_ "modernc.org/sqlite"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// merged gives the store a row of a peer.
func merged(key replica.Value, columns ...replica.Column) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, s *Store, _ *sqlite3.Conn) {
		put(t, s, replica.Row{
			Key:     replica.Key{Table: "t", Values: []replica.Value{key}},
			Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: 3}, From: 3, Columns: columns},
		})
	}
}

func ran(statements string) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, _ *Store, p *sqlite3.Conn) { must(t, p, statements) }
}

// at runs the statements with another time on the clock of the program.
func at(day float64, statements string) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, _ *Store, p *sqlite3.Conn) {
		if err := p.CreateFunction("julianday", 1, sqlite3.INNOCUOUS, func(ctx sqlite3.Context, _ ...sqlite3.Value) { ctx.ResultFloat(day) }); err != nil {
			t.Fatal(err)
		}
		must(t, p, statements)
	}
}

// everyValue writes each value of the model test as a key and in a column.
func everyValue(t *testing.T, _ *Store, p *sqlite3.Conn) {
	for _, v := range append(modelValues, str("0x10"), str(" 1 "), str("1e3")) {
		key := v
		if v.Type == replica.Null {
			key = whole(5)
		}
		if err := execute(p, `INSERT INTO t VALUES (?1, ?2) ON CONFLICT DO UPDATE SET a = excluded.a`, []replica.Value{key, v}); err != nil {
			t.Fatal(err)
		}
	}
}

// grown gives the rows of an old schema the new columns.
func grown(schema string) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, s *Store, p *sqlite3.Conn) {
		must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', NULL)`)
		if err := s.Apply(t.Context(), readSchema(t, schema)); err != nil {
			t.Fatal(err)
		}
	}
}

// ownFunction makes a table of the program that needs a function and a
// collation of the program.
func ownFunction(statements string) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, _ *Store, p *sqlite3.Conn) {
		if err := errors.Join(
			p.CreateFunction("mine", 1, sqlite3.DETERMINISTIC|sqlite3.INNOCUOUS, func(ctx sqlite3.Context, arg ...sqlite3.Value) { ctx.ResultInt64(arg[0].Int64()) }),
			p.CreateCollation("mine", func(a, b []byte) int { return len(a) - len(b) }),
		); err != nil {
			t.Fatal(err)
		}
		must(t, p, statements)
	}
}

// otherLibrary runs the statements in a library that has the module fts5.
func otherLibrary(statements string) func(*testing.T, *Store, *sqlite3.Conn) {
	return func(t *testing.T, s *Store, _ *sqlite3.Conn) {
		db, err := sql.Open("sqlite", s.files.path())
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(statements)
		if err := errors.Join(err, db.Close()); err != nil {
			t.Fatal(err)
		}
	}
}

// SQLite holds each of these files correctly, but the store would not write
// some of them itself. The agent empties a file that it calls damaged, so no
// check may do that here.
func TestAnUnusualFileIsNotDamaged(t *testing.T) {
	t.Parallel()
	const row = `INSERT INTO t VALUES ('one', 'x');`
	for _, c := range []struct {
		name, schema string
		write        func(*testing.T, *Store, *sqlite3.Conn)
	}{
		{"no rows", small, ran(``)},
		{"a merged row that a CHECK refuses", `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT CHECK (a <> 'no'))`, merged(str("one"), replica.Column{Name: "a", Value: str("no")})},
		{"a null where the default is another value", `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT DEFAULT 'x')`, ran(`INSERT INTO t VALUES ('one', NULL)`)},
		{"new columns whose default has another type", small, grown(`CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT, b TEXT NOT NULL DEFAULT 5, c INTEGER NOT NULL DEFAULT '5', d REAL NOT NULL DEFAULT 1, e NUMERIC DEFAULT '1.0', f BLOB NOT NULL DEFAULT x'', g DEFAULT 1.0)`)},
		{"a new CHECK that the old rows break", small, grown(`CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT, b INTEGER DEFAULT NULL CHECK (a IS NOT NULL OR b > 1))`)},
		{"every value with no type", `CREATE TABLE t (k NOT NULL PRIMARY KEY, a)`, everyValue},
		{"every value as text", `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)`, everyValue},
		{"every value as an integer", `CREATE TABLE t (k INTEGER NOT NULL PRIMARY KEY, a INTEGER) WITHOUT ROWID`, everyValue},
		{"every value as a real", `CREATE TABLE t (k REAL NOT NULL PRIMARY KEY, a REAL)`, everyValue},
		{"every value as a number", `CREATE TABLE t (k NUMERIC NOT NULL PRIMARY KEY, a NUMERIC)`, everyValue},
		{"every value as a blob", `CREATE TABLE t (k BLOB NOT NULL PRIMARY KEY, a BLOB)`, everyValue},
		{"every value in a strict table", `CREATE TABLE t (k ANY NOT NULL PRIMARY KEY, a ANY) STRICT`, everyValue},
		{"a UNIQUE column", `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT UNIQUE)`, ran(row)},
		{"a reference to a row that is not there", `CREATE TABLE o (id TEXT NOT NULL PRIMARY KEY); CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT REFERENCES o)`, ran(`PRAGMA foreign_keys = OFF;` + row)},
		{"a row from 1970", small, at(2440587.5, row)},
		{"a row from 2262", small, at(2547339, row)},
		{"row IDs at both ends", small, ran(`INSERT INTO t(rowid, k) VALUES (-9223372036854775808, 'a'), (-5, 'b'), (0, 'c'), (9223372036854775807, 'd')`)},
		{"a deleted row", small, ran(row + `DELETE FROM t`)},
		{"after a VACUUM", small, ran(row + `INSERT INTO t VALUES ('two', 'x'); DELETE FROM t WHERE k = 'one'; VACUUM`)},
		{"after ANALYZE", small, ran(row + `ANALYZE; PRAGMA user_version = 7`)},
		{"a table of a program with a row that its CHECK refuses", small, ran(row + `CREATE TABLE own (x CHECK (x > 1)); PRAGMA ignore_check_constraints = ON; INSERT INTO own VALUES (1)`)},
		{"a CHECK with a function of a program", small, ownFunction(row + `CREATE TABLE own (x CHECK (mine(x) = 1)); INSERT INTO own VALUES (1)`)},
		{"an index with a function of a program", small, ownFunction(row + `CREATE TABLE own (x); CREATE INDEX own_x ON own(mine(x)); INSERT INTO own VALUES (1)`)},
		{"a condition of an index with a function of a program", small, ownFunction(row + `CREATE TABLE own (x); CREATE INDEX own_x ON own(x) WHERE mine(x) > 0; INSERT INTO own VALUES (1)`)},
		{"a generated column with a function of a program", small, ownFunction(row + `CREATE TABLE own (x, y AS (mine(x)) STORED); INSERT INTO own VALUES (1)`)},
		{"a collation of a program", small, ownFunction(row + `CREATE TABLE own (x TEXT COLLATE mine); CREATE INDEX own_x ON own(x); INSERT INTO own VALUES ('a'), ('bb')`)},
		{"a view and a trigger with a function of a program", small, ownFunction(row + `CREATE VIEW v AS SELECT mine(a) FROM t; CREATE TABLE own (x); CREATE TRIGGER own_t AFTER INSERT ON own BEGIN SELECT mine(new.x); END; INSERT INTO own VALUES (1)`)},
		{"a search index of a program", small, otherLibrary(row + `CREATE VIRTUAL TABLE words USING fts5(x); INSERT INTO words VALUES ('one two')`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), filepath.Join(t.TempDir(), "aside")
			schema, err := schemaWith(t.Context(), c.schema, nil) // as a release with other rules
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(t.Context(), Options{Dir: dir, Schema: schema, BootID: testBoot})
			if err != nil {
				t.Fatal(err)
			}
			c.write(t, s, program(t, dir))
			sealAll(t, s)
			if err := s.Check(); err != nil {
				t.Errorf("the check of the store: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, FileName)
			if err := checkFile(t.Context(), prepared(t, dir), maxCheckMemory); err != nil {
				t.Errorf("the check after %v: %v", ErrMemory, err)
			}
			if err := agentCheck(name); err != nil {
				t.Errorf("the check of the indexes: %v", err)
			}
			s, err = Open(t.Context(), Options{Dir: dir, BootID: "another boot"})
			if err != nil {
				t.Fatalf("Open in another boot: %v", err)
			}
			defer s.Close()
			logic, err := replica.Open(s, 1, replica.Config{NewSite: NewSite})
			if err != nil {
				t.Fatal(err)
			}
			for whole := false; !whole; {
				var out replica.Output
				if out, whole, err = logic.Scrub(today()*24*60*60*1000, 100); err != nil || len(out.Alerts) > 0 {
					t.Fatalf("the scrub gave the alerts %+v and the error %v", out.Alerts, err)
				}
			}
			rows := len(changes(t, s, 0))
			if err := setAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			into, err := Open(t.Context(), Options{Dir: t.TempDir(), Schema: s.Schema(), BootID: testBoot})
			if err != nil {
				t.Fatal(err)
			}
			defer into.Close()
			if found, err := Salvage(t.Context(), aside, into); err != nil || found.Rows != rows || len(found.Problems) > 0 {
				t.Errorf("of %d rows, Salvage gave %+v and the error %v", rows, found, err)
			}
		})
	}
}

// agentCheck is the daily check of the agent, for every table. An error that is
// not damage only leaves the table for the next day.
func agentCheck(name string) error {
	c, err := sqlite3.OpenFlags(name, sqlite3.OPEN_READONLY)
	if err != nil {
		return err
	}
	defer c.Close()
	var tables []string
	if err := each(c, func(r *sqlite3.Stmt) error { tables = append(tables, r.ColumnText(0)); return nil },
		`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`); err != nil {
		return err
	}
	for _, table := range tables {
		if err := each(c, func(r *sqlite3.Stmt) error {
			if text := r.ColumnText(0); text != "ok" {
				return errors.New(table + ": " + text)
			}
			return nil
		}, `PRAGMA integrity_check(`+quote(table)+`)`); err != nil && !errors.Is(err, sqlite3.ERROR) {
			return err
		}
	}
	return nil
}

// A program can keep a table with a collation of its own next to the others. The
// check leaves that table out, and still finds damage in the rest.
func TestTheCheckLeavesOutOnlyWhatSQLiteCannotRead(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	ownFunction(`CREATE TABLE own (x TEXT COLLATE mine PRIMARY KEY)`)(t, s, p)
	must(t, p, `WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) INSERT INTO t SELECT i, i FROM n`)
	var root int64
	if err := each(p, func(r *sqlite3.Stmt) error { root = r.ColumnInt64(0); return nil }, `SELECT rootpage FROM sqlite_schema WHERE name = 'liken_sync_t'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		t.Errorf("before the damage: %v", err)
	}
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(p.Close(), s.Close(), os.Remove(filepath.Join(dir, FileName+"-wal"))); err != nil {
		t.Fatal(err)
	}
	breakFile(t, dir, (root-1)*pageSize, pageSize)
	if err := checkFile(t.Context(), prepared(t, dir), maxCheckMemory); !errors.Is(err, ErrDamaged) {
		t.Errorf("after the damage: %v, want %v", err, ErrDamaged)
	}
}
