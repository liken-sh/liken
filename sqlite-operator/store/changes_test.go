package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// manyTables has 25 tables. A third of its rows went to the tables in turn, and
// the others in runs to one table.
func manyTables(t testing.TB, rows int) *Store {
	var schema strings.Builder
	for i := range 25 {
		fmt.Fprintf(&schema, "CREATE TABLE t%d (id TEXT NOT NULL PRIMARY KEY, v TEXT NOT NULL DEFAULT '') WITHOUT ROWID;", i)
	}
	dir := t.TempDir()
	s := openStore(t, dir, schema.String())
	c := program(t, dir)
	must(t, c, "BEGIN")
	for i := range rows {
		table := i / 700
		if i%3 == 0 {
			table = i
		}
		must(t, c, fmt.Sprintf("INSERT INTO t%d VALUES ('%d', 'row')", table%25, i))
	}
	must(t, c, "COMMIT")
	return s
}

func changesAfter(t testing.TB, s *Store, after int64, most int) (seqs []int64) {
	t.Helper()
	if err := s.View(func(tx replica.Tx) error {
		return tx.Changes(after, func(c replica.Change) bool {
			seqs = append(seqs, c.Seq)
			return len(seqs) < most
		})
	}); err != nil {
		t.Fatal(err)
	}
	return seqs
}

func TestChangesOfManyTablesHaveNoGapAndOneOrder(t *testing.T) {
	const rows = 5000
	s := manyTables(t, rows)
	all := changesAfter(t, s, 0, rows+1)
	if len(all) != rows || !slices.IsSorted(all) || len(slices.Compact(slices.Clone(all))) != rows {
		t.Fatalf("%d of %d changes, in order: %v", len(all), rows, slices.IsSorted(all))
	}
	for _, from := range []int{1, 3, 4, 5, 699, 700, 2047, rows - 1} {
		if got := changesAfter(t, s, all[from-1], rows); !slices.Equal(got, all[from:]) {
			t.Errorf("after change %d: %d changes, want the %d that follow", from, len(got), rows-from)
		}
	}
}

// BenchmarkAPageOfManyTables is one step of the scrub, or one push.
func BenchmarkAPageOfManyTables(b *testing.B) {
	s := manyTables(b, 50_000)
	for b.Loop() {
		changesAfter(b, s, 20_000, 256)
	}
}
