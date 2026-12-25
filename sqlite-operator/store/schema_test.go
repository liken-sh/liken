package store

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func readSchema(t testing.TB, text string) *Schema {
	t.Helper()
	s, err := ReadSchema(t.Context(), text)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadSchemaRefuses(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ name, text, want string }{
		{"no primary key", `CREATE TABLE t(a)`, `table "t" has no primary key`},
		{"a key that can be null", `CREATE TABLE t(k TEXT PRIMARY KEY)`, `table "t", key column "k" can be null: write "k" TEXT NOT NULL`},
		{"one of two key columns can be null", `CREATE TABLE t(a TEXT NOT NULL, b INT, PRIMARY KEY(a,b))`, `key column "b" can be null`},
		{"a key with a collation", `CREATE TABLE t(k TEXT NOT NULL COLLATE NOCASE PRIMARY KEY)`, `key column "k" has the collation NOCASE`},
		{"a collation in the key only", `CREATE TABLE t(k TEXT NOT NULL, PRIMARY KEY(k COLLATE RTRIM))`, `key column "k" has the collation RTRIM`},
		{"a collation hidden by the key", `CREATE TABLE t(k TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(k COLLATE BINARY))`, `key column "k" has the collation NOCASE`},
		{"a rowid key", `CREATE TABLE t(id INTEGER PRIMARY KEY)`, `table "t", column "id" is an INTEGER PRIMARY KEY`},
		{"a rowid key that is not null", `CREATE TABLE t(id INTEGER NOT NULL PRIMARY KEY)`, `add WITHOUT ROWID`},
		{"autoincrement", `CREATE TABLE t(id INTEGER PRIMARY KEY AUTOINCREMENT)`, `AUTOINCREMENT`},
		{"a unique column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, u UNIQUE)`, `table "t", column "u" is UNIQUE`},
		{"a unique pair", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, u, v, UNIQUE(u,v))`, `columns "u", "v" are UNIQUE`},
		{"a unique index", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, u); CREATE UNIQUE INDEX i ON t(u)`, `index "i"`},
		{"a unique expression", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, u); CREATE UNIQUE INDEX i ON t(lower(u)) WHERE u > 1`, `index "i"`},
		{"a foreign key", `CREATE TABLE p(k TEXT NOT NULL PRIMARY KEY); CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, p REFERENCES p)`, `table "t", column "p" references table "p"`},
		{"a generated column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a, b AS (a+1))`, `column "b" is generated`},
		{"a stored generated column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a, b AS (a+1) STORED)`, `column "b" is generated`},
		{"a reserved table", `CREATE TABLE Liken_x(k TEXT NOT NULL PRIMARY KEY)`, `starts with liken_`},
		{"a reserved column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, sqlite_a)`, `starts with sqlite_`},
		{"a reserved index", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a); CREATE INDEX liken_i ON t(a)`, `starts with liken_`},
		{"a virtual table", `CREATE VIRTUAL TABLE t USING fts5(a)`, `a virtual table`},
		{"a trigger", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); CREATE TRIGGER x AFTER INSERT ON t BEGIN SELECT 1; END`, `a trigger`},
		{"a view", `CREATE VIEW v AS SELECT 1`, `a view`},
		{"a temporary table", `CREATE TEMP TABLE t(k TEXT NOT NULL PRIMARY KEY)`, `a temporary table`},
		{"a table from a query", `CREATE TABLE t AS SELECT 1`, `a query`},
		{"attach", `ATTACH '/etc/passwd' AS x`, `ATTACH`},
		{"attach by vacuum", `VACUUM INTO '/nowhere/file'`, `ATTACH`},
		{"pragma", `PRAGMA journal_mode=DELETE`, `PRAGMA`},
		{"insert", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); INSERT INTO t VALUES(1)`, `INSERT`},
		{"insert into the schema", `INSERT INTO sqlite_schema VALUES(1,2,3,4,5)`, `sqlite_master may not be modified`},
		{"delete", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); DELETE FROM t`, `DELETE`},
		{"update", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); UPDATE t SET k = 1`, `UPDATE`},
		{"analyze", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); ANALYZE t`, `ANALYZE`},
		{"select", `SELECT randomblob(1000000000)`, `a query`},
		{"drop", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); DROP TABLE t`, `DROP`},
		{"alter", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); ALTER TABLE t ADD COLUMN a`, `ALTER TABLE`},
		{"a transaction", `BEGIN`, `a transaction`},
		{"a syntax error", `CREATE TABL t(k)`, `statement 1`},
		{"no table", ` -- nothing`, `defines no table`},
		{"too long", strings.Repeat(" ", MaxSchema+1), `bytes`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ReadSchema(t.Context(), c.text)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got the error %v, want one with %q", err, c.want)
			}
		})
	}
}

func TestReadSchemaNamesEveryProblem(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	_, err := ReadSchema(t.Context(), `CREATE TABLE a(x); CREATE TABLE b(k TEXT PRIMARY KEY)`)
	for _, want := range []string{`table "a"`, `table "b"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got the error %v, want one with %q", err, want)
		}
	}
}

func TestReadSchemaStopsAtTheDeadline(t *testing.T) {
	var many strings.Builder
	for i := range 6000 {
		many.WriteString("CREATE TABLE a" + strings.Repeat("b", i%7) + string(rune('a'+i%26)) + strings.Repeat("c", i/500) + "(x);")
	}
	for _, c := range []struct{ name, text string }{
		{"many statements", many.String()},
		{"deep nesting", "CREATE TABLE t(k CHECK(" + strings.Repeat("(", 100000) + "1" + strings.Repeat(")", 100000) + "))"},
		{"a recursive query", "CREATE TABLE t AS WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r) SELECT count(*) FROM r"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			if _, err := ReadSchema(ctx, c.text); err == nil {
				t.Error("the text was accepted")
			}
			if took := time.Since(start); took > 3*time.Second {
				t.Errorf("the check took %s", took)
			}
		})
	}
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	integer := func(i int64) *replica.Value { return &replica.Value{Type: replica.Integer, Integer: i} }
	text := func(s string) *replica.Value { return &replica.Value{Type: replica.Text, Bytes: []byte(s)} }
	real := func(f float64) *replica.Value { return &replica.Value{Type: replica.Real, Real: f} }
	for _, c := range []struct {
		column string
		want   *replica.Value
	}{
		{"a", &replica.Value{}},
		{"a TEXT NOT NULL", nil},
		{"a INTEGER NOT NULL DEFAULT 0", integer(0)},
		{"a TEXT DEFAULT 5", text("5")},
		{"a INTEGER DEFAULT '5'", integer(5)},
		{"a REAL DEFAULT 5", real(5)},
		{"a DEFAULT -1.5", real(-1.5)},
		{"a DEFAULT -0.0", real(0)},
		{"a INTEGER DEFAULT -0.0", integer(0)},
		{"a DEFAULT 1e999", real(math.Inf(1))},
		{"a DEFAULT x'00ff'", &replica.Value{Type: replica.Blob, Bytes: []byte{0, 255}}},
		{"a DEFAULT 'it''s'", text("it's")},
		{"a DEFAULT NULL", &replica.Value{}},
		{"a DEFAULT TRUE", integer(1)},
		{"a DEFAULT (1 /* one */ -- more\n)", integer(1)},
		{"a DEFAULT CURRENT_TIMESTAMP", nil},
		{"a DEFAULT (random())", nil},
	} {
		t.Run(c.column, func(t *testing.T) {
			got := readSchema(t, "CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, "+c.column+")").Tables[0].Columns[0].Default
			if (got == nil) != (c.want == nil) || got != nil && !got.Equal(*c.want) {
				t.Errorf("got the default %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestReadSchemaKeepsTheOrderOfTheKey(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := readSchema(t, `CREATE TABLE t(a INT NOT NULL, x, b TEXT NOT NULL, PRIMARY KEY(b, a)) WITHOUT ROWID`)
	got := s.Tables[0]
	if len(got.Key) != 2 || got.Key[0].Name != "b" || got.Key[1].Name != "a" || got.Columns[0].Name != "x" {
		t.Errorf("got the key %+v and the columns %+v", got.Key, got.Columns)
	}
}
