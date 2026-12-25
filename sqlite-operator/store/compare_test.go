package store

import (
	"slices"
	"strings"
	"testing"
)

const plays = `CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0 CHECK (position >= 0));
CREATE INDEX by_position ON plays(position)`

func TestCompareAccepts(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, old, new string
		want           []string
	}{
		{"no change", plays, plays, nil},
		{"a name in brackets", plays, strings.Replace(plays, "(id", "([id]", 1), nil},
		{"another layout and comments", plays,
			"create table plays(\n  \"id\" text not null /* the key */ primary key,\n  position integer not null default 0 check(position>=0) -- seconds\n);\ncreate index by_position on plays ( position );", nil},
		{"a new column", plays, strings.Replace(plays, "0));", "0), note TEXT COLLATE NOCASE DEFAULT 'a,b)' CHECK (note <> ''));", 1),
			[]string{`ALTER TABLE "plays" ADD COLUMN note TEXT COLLATE NOCASE DEFAULT 'a,b)' CHECK (note <> '')`}},
		{"a new column before a table constraint",
			`CREATE TABLE t(a INT NOT NULL, b, PRIMARY KEY(a), CHECK(b > 1))`,
			`CREATE TABLE t(a INT NOT NULL, b, "c,d" DEFAULT (1), PRIMARY KEY(a), CHECK(b > 1))`,
			[]string{`ALTER TABLE "t" ADD COLUMN "c,d" DEFAULT (1)`}},
		{"a new table and its index", plays, plays + `; CREATE TABLE u(k INT NOT NULL PRIMARY KEY, v) WITHOUT ROWID; CREATE INDEX v ON u(v)`,
			[]string{`CREATE TABLE u(k INT NOT NULL PRIMARY KEY, v) WITHOUT ROWID`, `CREATE INDEX v ON u(v)`}},
		{"an index less", plays, strings.Split(plays, ";")[0], []string{`DROP INDEX "by_position"`}},
		{"another index with the same name", plays, strings.Replace(plays, "plays(position)", "plays(position DESC)", 1),
			[]string{`DROP INDEX "by_position"`, `CREATE INDEX by_position ON plays(position DESC)`}},
		{"nothing before", "", `CREATE TABLE u(k INT NOT NULL PRIMARY KEY)`, []string{`CREATE TABLE u(k INT NOT NULL PRIMARY KEY)`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var old *Schema
			if c.old != "" {
				old = readSchema(t, c.old)
			}
			got, err := Compare(t.Context(), old, readSchema(t, c.new))
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("got %q and the error %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestCompareRefuses(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const base = `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a INT DEFAULT 1 CHECK(a > 0), b TEXT)`
	for _, c := range []struct{ name, new, want string }{
		{"a removed table", `CREATE TABLE u(k TEXT NOT NULL PRIMARY KEY)`, `table "t" is missing`},
		{"a renamed table", strings.Replace(base, "t(", "T(", 1), `table "t" is missing`},
		{"a removed column", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a INT DEFAULT 1 CHECK(a > 0))`, `column "b" is missing`},
		{"a renamed column", strings.Replace(base, "b TEXT", "c TEXT", 1), `column "b" is missing`},
		{"another case of a name", strings.Replace(base, "b TEXT", "B TEXT", 1), `column "b" is missing`},
		{"another type", strings.Replace(base, "b TEXT", "b BLOB", 1), `column "b" has the type "BLOB" and had "TEXT"`},
		{"another default", strings.Replace(base, "DEFAULT 1", "DEFAULT 2", 1), `column "a" has the default "2" and had "1"`},
		{"a default less", strings.Replace(base, "DEFAULT 1", "", 1), `column "a" has no default and had "1"`},
		{"not null", strings.Replace(base, "b TEXT", "b TEXT NOT NULL", 1), `column "b" is NOT NULL now`},
		{"null", strings.Replace(base, "k TEXT NOT NULL", "k TEXT NOT NULL ON CONFLICT REPLACE", 1), `table "t"`},
		{"another collation", strings.Replace(base, "b TEXT", "b TEXT COLLATE NOCASE", 1), `column "b" has the collation "NOCASE" and had "BINARY"`},
		{"another check", strings.Replace(base, "a > 0", "a > 1", 1), `the definition of a column or a constraint changed`},
		{"a new check", strings.Replace(base, "b TEXT", "b TEXT, CHECK(b <> a)", 1), `the definition of a column or a constraint changed`},
		{"another key", `CREATE TABLE t(k TEXT NOT NULL, a INT NOT NULL DEFAULT 1 CHECK(a > 0), b TEXT, PRIMARY KEY(k, a))`, `the primary key is ("k", "a") and was ("k")`},
		{"a default more", strings.Replace(base, "b TEXT", "b TEXT DEFAULT 'x'", 1), `column "b" has the default "'x'" and had none`},
		{"without rowid", base + ` WITHOUT ROWID`, `WITHOUT ROWID`},
		{"strict", base + ` STRICT`, `STRICT`},
		{"a new column in the middle", strings.Replace(base, "b TEXT", "c, b TEXT", 1), `new column "c" is before column "b"`},
		{"a new column with no default", strings.Replace(base, "b TEXT", "b TEXT, c NOT NULL", 1), `new column "c" is NOT NULL and has no default`},
		{"a new column with a default that is not constant", strings.Replace(base, "b TEXT", "b TEXT, c DEFAULT CURRENT_TIMESTAMP", 1), `new column "c" has the default "CURRENT_TIMESTAMP"`},
		{"a new column with a null default", strings.Replace(base, "b TEXT", "b TEXT, c NOT NULL DEFAULT NULL", 1), `new column "c" is NOT NULL`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Compare(t.Context(), readSchema(t, base), readSchema(t, c.new))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %q and the error %v, want one with %q", got, err, c.want)
			}
		})
	}
}

func TestAColumnThatCanBeNullNow(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	old := `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a TEXT NOT NULL DEFAULT '')`
	_, err := Compare(t.Context(), readSchema(t, old), readSchema(t, strings.Replace(old, "TEXT NOT NULL DEFAULT", "TEXT DEFAULT", 1)))
	if want := `column "a" was NOT NULL`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got the error %v, want one with %q", err, want)
	}
}
