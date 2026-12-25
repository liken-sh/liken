package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// keyMove is one way in which a statement can change a key, or seem to. Each
// begins with the rows one, two, and three, and with a deleted row four.
type keyMove struct {
	name, table, before, sql string
	touched                  int64  // how many keys get a new version
	since                    string // the SQLite that has the syntax
}

const (
	oneColumn    = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)`
	noRowID      = oneColumn + ` WITHOUT ROWID`
	firstOfTwo   = `CREATE TABLE t (k TEXT NOT NULL, b INTEGER NOT NULL DEFAULT 0, a TEXT, PRIMARY KEY (k, b))`
	secondOfTwo  = `CREATE TABLE t (b INTEGER NOT NULL DEFAULT 0, k TEXT NOT NULL, a TEXT, PRIMARY KEY (b, k))`
	namedAsRowID = `CREATE TABLE t ("rowid" TEXT NOT NULL PRIMARY KEY, a TEXT)`
)

var keyMoves = []keyMove{
	{"the key", oneColumn, ``, `UPDATE t SET k = 'five' WHERE k = 'one'`, 2, ""},
	{"the key in other letters", oneColumn, ``, `UPDATE T SET [K] = 'five' WHERE k = 'one'`, 2, ""},
	{"the key with another column", oneColumn, ``, `UPDATE t SET (a, k) = ('x', 'five') WHERE k = 'one'`, 2, ""},
	{"every key", oneColumn, ``, `UPDATE t SET k = k || '!'`, 6, ""},
	{"the key of a deleted row", oneColumn, ``, `UPDATE t SET k = 'four' WHERE k = 'one'`, 2, ""},
	{"the key to itself", oneColumn, ``, `UPDATE t SET k = k`, 0, ""},
	{"the key to itself with a new value", oneColumn, ``, `UPDATE t SET k = k, a = 'new' WHERE k = 'one'`, 1, ""},
	{"another column", oneColumn, ``, `UPDATE t SET a = 'new' WHERE k = 'one'`, 1, ""},
	{"WITHOUT ROWID", noRowID, ``, `UPDATE t SET k = 'five' WHERE k = 'one'`, 2, ""},
	{"the first of two columns", firstOfTwo, ``, `UPDATE t SET k = 'five' WHERE k = 'one'`, 2, ""},
	{"the second of two columns", firstOfTwo, ``, `UPDATE t SET b = 7 WHERE k = 'one'`, 2, ""},
	{"the second column, which is first in the key", secondOfTwo, ``, `UPDATE t SET b = 7 WHERE k = 'one'`, 2, ""},
	{"both columns", firstOfTwo, ``, `UPDATE t SET b = 7, k = 'five' WHERE k = 'one'`, 2, ""},
	{"an upsert", oneColumn, ``, `INSERT INTO t VALUES ('one', 'x') ON CONFLICT (k) DO UPDATE SET k = 'five'`, 2, ""},
	{"an upsert of the second column", firstOfTwo, ``, `INSERT INTO t(k) VALUES ('one') ON CONFLICT (k, b) DO UPDATE SET b = 7`, 2, ""},
	{"OR REPLACE", oneColumn, ``, `UPDATE OR REPLACE t SET k = 'two' WHERE k = 'one'`, 2, ""},
	{"FROM", oneColumn, ``, `UPDATE t SET k = s.v FROM (SELECT 'five' AS v) AS s WHERE k = 'one'`, 2, "3.33"},
	{"a trigger of the program", oneColumn, `CREATE TEMP TRIGGER p AFTER UPDATE OF a ON main.t BEGIN UPDATE t SET k = 'five' WHERE k = new.k; END`, `UPDATE t SET a = 'new' WHERE k = 'one'`, 2, ""},
	{"a trigger of the program for an insert", oneColumn, `CREATE TEMP TRIGGER p AFTER INSERT ON main.t BEGIN UPDATE t SET k = new.k || '!' WHERE k = new.k; END`, `INSERT INTO t VALUES ('five', 'x')`, 2, ""},
	{"a trigger on another table", oneColumn, `CREATE TABLE other(x); CREATE TRIGGER p AFTER INSERT ON other BEGIN UPDATE t SET k = new.x WHERE k = 'one'; END`, `INSERT INTO other VALUES ('five')`, 2, ""},
	{"a view", oneColumn, `CREATE VIEW v AS SELECT k AS n, a FROM t; CREATE TRIGGER p INSTEAD OF UPDATE ON v BEGIN UPDATE t SET k = new.n WHERE k = old.n; END`, `UPDATE v SET n = 'five' WHERE n = 'one'`, 2, ""},
	{"a renamed column", oneColumn, `ALTER TABLE t RENAME COLUMN k TO renamed`, `UPDATE t SET renamed = 'five' WHERE renamed = 'one'`, 2, "3.25"},
	{"a renamed second column", firstOfTwo, `ALTER TABLE t RENAME COLUMN b TO renamed`, `UPDATE t SET renamed = 7 WHERE k = 'one'`, 2, "3.25"},
	// The rowid is no key here. The schema refuses the tables where it is one.
	{"the rowid", oneColumn, ``, `UPDATE t SET rowid = 70, a = 'new' WHERE k = 'one'`, 1, ""},
	{"a key with the name rowid", namedAsRowID, ``, `UPDATE t SET rowid = 'five' WHERE rowid = 'one'`, 2, ""},
	{"the rowid beside a key with its name", namedAsRowID, ``, `UPDATE t SET oid = 70 WHERE rowid = 'one'`, 0, ""},
}

// The move trigger runs only for a statement that names a column of the key,
// because compiling it doubles the time of an update. A move that it does not
// see is a lost edit: the old key stays on the other nodes, and the new one
// never arrives there.
func TestEachWayToChangeAKey(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, m := range keyMoves {
		for _, recursive := range []string{"OFF", "ON"} {
			t.Run(m.name+", recursive triggers "+recursive, func(t *testing.T) {
				dir := t.TempDir()
				openStore(t, dir, m.table)
				c := program(t, dir)
				must(t, c, `PRAGMA recursive_triggers = `+recursive)
				key := "k"
				if m.table == namedAsRowID {
					key = "rowid"
				}
				must(t, c, fmt.Sprintf(`INSERT INTO t("%s", a) VALUES ('one', 'x'), ('two', 'y'), ('three', 'z'), ('four', 'w')`, key))
				must(t, c, `DELETE FROM t WHERE a = 'w'`)
				must(t, c, m.before)
				before := count(t, c, `SELECT seq FROM liken_state`)
				must(t, c, m.sql)
				if got := count(t, c, fmt.Sprintf(`SELECT count(*) FROM liken_sync_t WHERE liken_seq > %d`, before)); got != m.touched {
					t.Errorf("%d keys have a new version, want %d", got, m.touched)
				}
				mine, theirs := keyNames(t, c, "t"), keyNames(t, c, "liken_sync_t")
				if n := count(t, c, fmt.Sprintf(`SELECT count(*) FROM liken_sync_t WHERE liken_dead = ((%s) IN (SELECT %s FROM t))`, theirs, mine)); n != 0 {
					t.Errorf("%d versions are wrong about whether the row is deleted", n)
				}
				if n := count(t, c, fmt.Sprintf(`SELECT count(*) FROM t WHERE (%s) NOT IN (SELECT %s FROM liken_sync_t)`, mine, theirs)); n != 0 {
					t.Errorf("%d rows have no version", n)
				}
			})
		}
	}
}

func keyNames(t *testing.T, c *sqlite3.Conn, table string) string {
	t.Helper()
	var names []string
	if err := each(c, func(row *sqlite3.Stmt) error {
		names = append(names, quote(row.ColumnText(0)))
		return nil
	}, `SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`, table); err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, ", ")
}
