package store

import (
	"fmt"
	"math"
	"testing"
)

// A time below 0 marks a version that the replication logic doubts, and every
// whole version wins against it. So an edit never has one, even when the clock
// is before 1970 or the edit is on top of such a version.
func TestTheTimeOfAnEditIsNeverBelowOne(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const unix = 2440587.5 // the Julian day of 1970-01-01
	for _, clock := range []struct {
		name string
		day  float64
	}{{"1969", unix - 200}, {"1970", unix}} {
		for _, edit := range []struct {
			name, sql, key string
			// next is the time after a row with the time 1000.
			next int64
		}{
			{"a new row", `INSERT INTO t(k, a) VALUES ('new', 'x')`, "new", 1},
			{"an update", `UPDATE t SET a = 'y'`, "one", 1001},
			{"a deletion", `DELETE FROM t`, "one", 1001},
			{"the old key of a moved row", `UPDATE t SET k = 'two'`, "one", 1001},
			{"the new key of a moved row", `UPDATE t SET k = 'two'`, "two", 1},
			{"a replaced row", `INSERT OR REPLACE INTO t(k, a) VALUES ('one', 'z')`, "one", 1001},
		} {
			for _, old := range []int64{math.MinInt64, -1, 1000} {
				t.Run(fmt.Sprintf("%s in %s after %d", edit.name, clock.name, old), func(t *testing.T) {
					t.Parallel()
					dir := t.TempDir()
					s := openStore(t, dir, small)
					p := program(t, dir)
					must(t, p, `INSERT INTO t(k, a) VALUES ('one', 'x')`)
					if err := s.writer.exec(`UPDATE liken_sync_t SET liken_at = ?`, old); err != nil {
						t.Fatal(err)
					}
					at(clock.day, edit.sql)(t, s, p)
					want := int64(1)
					if old == 1000 {
						want = edit.next
					}
					if got := count(t, p, `SELECT liken_at FROM liken_sync_t WHERE k = '`+edit.key+`'`); got != want {
						t.Errorf("the time is %d, and %d was expected", got, want)
					}
				})
			}
		}
	}
}
