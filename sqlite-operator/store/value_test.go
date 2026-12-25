package store

import (
	"math"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Two copies agree on a row only when the second one reads back what the
// first one read, whatever the type of the column does to the value.
func TestAMergedRowKeepsItsChecksum(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, declared := range []string{"", "INTEGER", "NUMERIC", "REAL", "TEXT", "BLOB"} {
		t.Run(declared, func(t *testing.T) {
			schema := `CREATE TABLE t (k ` + declared + ` NOT NULL PRIMARY KEY, a ` + declared + `) WITHOUT ROWID`
			from, to := t.TempDir(), t.TempDir()
			writer, reader := openStore(t, from, schema), openStore(t, to, schema)
			c := program(t, from)
			for _, v := range append(modelValues, float(math.Copysign(0, -1)), str("0x10"), str(" 1 "), str("1e3")) {
				key := v
				if v.Type == replica.Null {
					key = whole(5)
				}
				if err := execute(c, `INSERT INTO t VALUES (?1, ?2) ON CONFLICT DO UPDATE SET a = excluded.a`, []replica.Value{key, v}); err != nil {
					t.Fatal(err)
				}
			}
			var rows []replica.Row
			for _, change := range changes(t, writer, 0) {
				rows = append(rows, change.Row)
			}
			put(t, reader, rows...)
			for i, got := range changes(t, reader, 0) {
				if got.Row.Sum() != rows[i].Sum() || got.Sum != rows[i].Sum() {
					t.Errorf("got  %+v\nwant %+v", got.Row, rows[i])
				}
			}
		})
	}
}

func changes(t testing.TB, s *Store, after int64) (all []replica.Change) {
	t.Helper()
	if err := s.View(func(tx replica.Tx) error {
		return tx.Changes(after, func(c replica.Change) bool { all = append(all, c); return true })
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

func put(t testing.TB, s *Store, rows ...replica.Row) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) error {
		for _, r := range rows {
			if err := tx.Put(r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
