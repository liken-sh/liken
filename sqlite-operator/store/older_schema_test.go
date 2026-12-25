package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// openToClose is openStore for a test that closes the store itself.
func openToClose(t *testing.T, dir, schema string) *Store {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, schema), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The schema can change while a program runs that was written for the older one.
// Its connection has read that schema already, and it keeps prepared statements.
// SQLite prepares those again, now with the new triggers.
func TestAProgramWithAnOlderSchema(t *testing.T) {
	t.Parallel()
	next := small + `; CREATE TABLE u (k TEXT NOT NULL PRIMARY KEY)`
	next = strings.Replace(next, "a TEXT", "a TEXT, b INTEGER NOT NULL DEFAULT 5", 1)
	for _, driver := range []string{"sqlite3", "sqlite"} { // ncruces and modernc
		for name, change := range map[string]func(t *testing.T, dir string, s *Store) *Store{
			"while the agent runs": func(t *testing.T, _ string, s *Store) *Store {
				if err := s.Apply(t.Context(), readSchema(t, next)); err != nil {
					t.Fatal(err)
				}
				return s
			},
			"at a start": func(t *testing.T, dir string, s *Store) *Store {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				return openToClose(t, dir, next)
			},
		} {
			t.Run(driver+", "+name, func(t *testing.T) {
				dir := t.TempDir()
				s := openToClose(t, dir, small)
				db, err := sql.Open(driver, "file:"+filepath.Join(dir, FileName))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				db.SetMaxOpenConns(1)
				kept := map[string]*sql.Stmt{}
				for name, text := range map[string]string{
					"insert": `INSERT INTO t(k, a) VALUES (?1, 'x')`,
					"upsert": `INSERT INTO t(k, a) VALUES (?1, 'z') ON CONFLICT DO UPDATE SET a = excluded.a`,
					"update": `UPDATE t SET a = 'y' WHERE k = ?1`,
					"move":   `UPDATE t SET k = k || ' moved' WHERE k = ?1`,
					"delete": `DELETE FROM t WHERE k = ?1`,
				} {
					if kept[name], err = db.Prepare(text); err != nil {
						t.Fatal(err)
					}
				}
				write := func(when string) {
					t.Helper()
					for _, step := range []struct{ kept, key string }{
						{"insert", "changed"}, {"insert", "moved"}, {"insert", "deleted"},
						{"update", "changed"}, {"upsert", "changed"}, {"move", "moved"}, {"delete", "deleted"},
					} {
						if _, err := kept[step.kept].Exec(when + step.key); err != nil {
							t.Fatalf("%s, %s: %v", when, step.kept, err)
						}
					}
				}
				write("before ") // No peer has these edits, and the counter counts them.
				s = change(t, dir, s)
				write("after ")

				p := program(t, dir)
				checkShadow(t, p)
				rows := every(t, s) // It fails when the numbers of the edits do not fit.
				live := 0
				for _, r := range rows {
					if !r.Version.Dead {
						live++
					}
				}
				if live != 4 || len(rows) != 8 {
					t.Errorf("%d of %d keys have a row, want 4 of 8", live, len(rows))
				}
				if n := count(t, p, `SELECT count(*) FROM t WHERE b = 5`); n != 4 {
					t.Errorf("%d rows have the default of the new column, want 4", n)
				}
				if err := s.Update(func(tx replica.Tx) error { return nil }); err != nil {
					t.Error(err)
				}
				if err := s.Check(); err != nil {
					t.Error(err)
				}
				if err := s.Close(); err != nil {
					t.Error(err)
				}
				if _, fresh := reopen(t, dir, testBoot); fresh {
					t.Error("the next start took a new site")
				}
			})
		}
	}
}

// A transaction that began before the change still reads the older schema, and
// cannot write over the newer one.
func TestATransactionFromBeforeTheChangeOfTheSchema(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN`)
	if n := count(t, p, `SELECT count(*) FROM t`); n != 0 {
		t.Fatalf("%d rows", n)
	}
	if err := s.Apply(t.Context(), readSchema(t, strings.Replace(small, "a TEXT", "a TEXT, b TEXT", 1))); err != nil {
		t.Fatal(err)
	}
	if err := p.Exec(`INSERT INTO t(k, a) VALUES ('one', 'x')`); err == nil {
		t.Error("the transaction wrote with the older triggers")
	}
	must(t, p, `ROLLBACK; INSERT INTO t(k, a) VALUES ('one', 'x')`)
	if got := changes(t, s, 0); len(got) != 1 || fmt.Sprint(got[0].Row.Version.Columns) == "[]" {
		t.Errorf("got the changes %+v", got)
	}
}
