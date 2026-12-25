package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

func count(t testing.TB, c *sqlite3.Conn, sql string) (n int64) {
	t.Helper()
	if err := each(c, func(row *sqlite3.Stmt) error { n = row.ColumnInt64(0); return nil }, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// checkShadow checks that the shadow rows of t(k) say which rows exist, and
// that no row has no version.
func checkShadow(t testing.TB, c *sqlite3.Conn) {
	t.Helper()
	if n := count(t, c, `SELECT count(*) FROM liken_sync_t AS s WHERE liken_dead <> NOT EXISTS (SELECT 1 FROM t WHERE t.k = s.k)`); n != 0 {
		t.Errorf("%d shadow rows are wrong about whether the row is deleted", n)
	}
	if n := count(t, c, `SELECT count(*) FROM t WHERE k NOT IN (SELECT k FROM liken_sync_t)`); n != 0 {
		t.Errorf("%d rows have no version", n)
	}
}

// A program's TEMP trigger runs before the triggers of the copy, and can
// change the row again.
func TestTemporaryTriggersOfAProgram(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, trigger := range []string{
		`AFTER INSERT ON main.t BEGIN UPDATE t SET a = a || '!' WHERE k = new.k; END`,
		`AFTER INSERT ON main.t WHEN new.a <> 'again' BEGIN DELETE FROM t WHERE k = new.k; END`,
		`BEFORE INSERT ON main.t WHEN new.a <> 'again' BEGIN INSERT INTO t VALUES (new.k || '2', 'again'); END`,
		`AFTER UPDATE ON main.t WHEN new.k <> old.k BEGIN INSERT INTO t VALUES (old.k, 'again'); END`,
		`AFTER UPDATE ON main.t BEGIN DELETE FROM t WHERE k = new.k; END`,
		`BEFORE UPDATE ON main.t BEGIN UPDATE t SET a = 'before' WHERE k = old.k; END`,
		`BEFORE UPDATE ON main.t BEGIN DELETE FROM t WHERE k = old.k; END`,
		`AFTER DELETE ON main.t WHEN old.a <> 'again' BEGIN INSERT INTO t VALUES (old.k, 'again'); END`,
		`BEFORE DELETE ON main.t BEGIN UPDATE t SET a = 'before' WHERE k = old.k; END`,
	} {
		for _, recursive := range []string{"OFF", "ON"} {
			t.Run(trigger+" "+recursive, func(t *testing.T) {
				dir := t.TempDir()
				openStore(t, dir, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)`)
				c := program(t, dir)
				must(t, c, `PRAGMA recursive_triggers = `+recursive)
				must(t, c, `INSERT INTO t VALUES ('one', 'x'), ('two', 'y'), ('three', 'z')`)
				must(t, c, `CREATE TEMP TRIGGER program `+trigger)
				for _, sql := range []string{
					`INSERT INTO t VALUES ('four', 'x'), ('five', 'y')`,
					`INSERT OR REPLACE INTO t VALUES ('one', 'w'), ('six', 'y')`,
					`UPDATE t SET a = 'v' WHERE k IN ('two', 'five')`,
					`UPDATE OR REPLACE t SET k = 'one' WHERE k = 'three'`,
					`DELETE FROM t WHERE k <> 'six'`,
				} {
					// A nested change can break a constraint, and then SQLite
					// undoes the statement.
					err := c.Exec(sql)
					t.Logf("%s: %v", sql, err)
					checkShadow(t, c)
				}
			})
		}
	}
}

// SQLite allows 2,000 columns in a table and a depth of 1,000 in an
// expression.
func TestTriggersOfAWideTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	columns := make([]string, 1990)
	for i := range columns {
		columns[i] = fmt.Sprintf("c%d", i)
	}
	dir := t.TempDir()
	openStore(t, dir, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, `+strings.Join(columns, ", ")+`)`)
	c := program(t, dir)
	must(t, c, `INSERT INTO t(k) VALUES ('one')`)
	must(t, c, `UPDATE t SET c1989 = 1`)
	must(t, c, `UPDATE t SET c1989 = 1`)
	if n := count(t, c, `SELECT seq FROM liken_state`); n != 2 {
		t.Errorf("the counter is %d, want 2", n)
	}
}

func TestAProgramSeesOnlyItsOwnChanges(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)`)
	c := program(t, dir)
	must(t, c, `INSERT INTO t VALUES ('one', 'x'), ('two', 'y')`)
	if c.Changes() != 2 || c.LastInsertRowID() != 2 {
		t.Errorf("changes() is %d and last_insert_rowid() is %d", c.Changes(), c.LastInsertRowID())
	}
}
