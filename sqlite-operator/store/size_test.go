package store

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The key 'one' has 3 bytes.
func TestARowHasALimit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const rest = MaxRowBytes - 3
	text := func(s string, n int) replica.Value { return str(strings.Repeat(s, n)) }
	for _, c := range []struct {
		name    string
		sql     string
		value   replica.Value
		refused bool
	}{
		{"the limit", `INSERT INTO t VALUES ('one', ?, 0)`, text("x", rest), false},
		{"one byte more", `INSERT INTO t VALUES ('one', ?, 0)`, text("x", rest+1), true},
		{"one byte more in the key", `INSERT INTO t VALUES ('one2', ?, 0)`, text("x", rest), true},
		{"two bytes for each character", `INSERT INTO t VALUES ('one', ?, 0)`, text("é", rest/2), false},
		{"one character more", `INSERT INTO t VALUES ('one', ?, 0)`, text("é", rest/2+1), true},
		{"text after a NUL", `INSERT INTO t VALUES ('one', ?, 0)`, text("\x00", rest+1), true},
		{"a blob", `INSERT INTO t VALUES ('one', ?, 0)`, blob(strings.Repeat("\x00", rest)), false},
		{"a blob with one byte more", `INSERT INTO t VALUES ('one', ?, 0)`, blob(strings.Repeat("\x00", rest+1)), true},
		{"two columns together", `INSERT INTO t VALUES ('one', ?, 'x')`, text("x", rest), true},
		{"a number beside the limit", `INSERT INTO t VALUES ('one', ?, 123456789)`, text("x", rest), false},
		{"a number stored as text", `INSERT INTO t VALUES (1234, ?, 0)`, text("x", rest), true},
		{"or ignore", `INSERT OR IGNORE INTO t VALUES ('one', ?, 0)`, text("x", rest+1), true},
		{"or replace", `INSERT OR REPLACE INTO t VALUES ('old', ?, 0)`, text("x", rest+1), true},
		{"or fail", `INSERT OR FAIL INTO t VALUES ('one', ?, 0)`, text("x", rest+1), true},
		{"an upsert", `INSERT INTO t VALUES ('old', ?, 0) ON CONFLICT DO UPDATE SET a = excluded.a`, text("x", rest+1), true},
		{"an update", `UPDATE t SET a = ?`, text("x", rest+1), true},
		{"an update to the limit", `UPDATE t SET a = ?`, text("x", rest), false},
		{"an update or ignore", `UPDATE OR IGNORE t SET a = ?`, text("x", rest+1), true},
		{"a new key", `UPDATE t SET k = ?`, text("x", MaxRowBytes), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a, b)`)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('old', 'kept', 0)`)
			err := execute(p, c.sql, []replica.Value{c.value})
			if c.refused != (err != nil && strings.Contains(err.Error(), "at most 1048576 bytes")) {
				t.Errorf("got the error %v", err)
			}
			got := changes(t, s, 0)
			if c.refused {
				if len(got) != 1 || string(got[0].Version.Columns[0].Value.Bytes) != "kept" {
					t.Errorf("the refused statement left %d rows", len(got))
				}
				return
			}
			// Another copy accepts what the trigger accepted.
			row := got[len(got)-1].Row
			other := openStore(t, t.TempDir(), `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a, b)`)
			put(t, other, row)
			if err := other.Update(func(tx replica.Tx) error {
				return tx.AddLost(replica.LostRecord{Row: row, Day: 1, Reason: replica.LostToLaterEdit})
			}); err != nil {
				t.Error(err)
			}
		})
	}
}
