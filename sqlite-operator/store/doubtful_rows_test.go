package store

import (
	"fmt"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func TestDoubtfulRowsHasALimit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := openStore(t, t.TempDir(), salvageSchema)
	for _, key := range []replica.Key{{Table: "t", Values: []replica.Value{str("one")}}, {Table: "t", Values: []replica.Value{str("two")}},
		{Table: "w", Values: []replica.Value{{Type: replica.Integer, Integer: 7}}}} {
		row := remote("", -1000)
		row.Key, row.Version.Columns = key, []replica.Column{{Name: "x", Value: str("damaged")}}
		put(t, s, row)
	}
	whole := remote("whole", 1000)
	whole.Version.Columns = []replica.Column{{Name: "x", Value: str("x")}}
	put(t, s, whole)
	for _, c := range []struct{ limit, stopAfter, want int }{{0, 9, 0}, {2, 9, 2}, {3, 9, 3}, {256, 9, 3}, {256, 1, 1}} {
		t.Run(fmt.Sprintf("limit %d, stop after %d", c.limit, c.stopAfter), func(t *testing.T) {
			var got []string
			if err := s.View(func(view replica.Tx) error {
				return view.(*tx).DoubtfulRows(c.limit, func(key replica.Key) bool {
					got = append(got, fmt.Sprint(key))
					return len(got) < c.stopAfter
				})
			}); err != nil {
				t.Fatal(err)
			}
			slices.Sort(got)
			if len(slices.Compact(got)) != c.want || slices.Contains(got, fmt.Sprint(whole.Key)) {
				t.Errorf("got %v, want %d", got, c.want)
			}
		})
	}
}
