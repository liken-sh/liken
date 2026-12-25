package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// TestAnEditDoesNotClaimWhatARowWithNoVersionWas has a row whose version is gone,
// and which was the second edit of this copy. One peer sends the first edit back.
// The next edit here must not claim the second one, which only another peer has.
func TestAnEditDoesNotClaimWhatARowWithNoVersionWas(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	link := func(x, y string) {
		l.take(x)(l.nodes[x].copy.Connected(l.now, y))
		l.take(y)(l.nodes[y].copy.Connected(l.now, x))
		l.deliver()
	}
	cut := func(x, y string) {
		l.take(x)(l.nodes[x].copy.Disconnected(l.now, y))
		l.take(y)(l.nodes[y].copy.Disconnected(l.now, x))
	}
	for _, pair := range [][2]string{{"a", "b"}, {"a", "c"}, {"b", "c"}} {
		cut(pair[0], pair[1])
	}
	before, err := l.nodes["a"].disk.Image()
	l.must(err)
	l.write("a", 1, value(1))
	link("a", "b")
	cut("a", "b")
	l.write("a", 1, value(2))
	link("a", "c")
	cut("a", "c")

	// The same file, but its version of the row is gone, and the counter is not.
	l.must(l.nodes["a"].disk.Restore(before))
	for id := range int64(3) {
		l.write("a", 10+id, value(1))
	}
	if added, err := l.nodes["a"].disk.Stray(play(1), []replica.Column{{Name: "position", Value: value(2)}}); err != nil || !added {
		t.Fatalf("adding a row with no version: %v, %v", added, err)
	}
	l.start("a")
	l.scrub("a")
	link("a", "b")
	l.want(1, 1, "a", "b")
	l.now += 1000
	l.write("a", 1, value(3))
	link("a", "c")
	l.want(1, 3, "a", "c")
	found := false
	l.must(l.nodes["c"].store.View(func(tx replica.Tx) error {
		return tx.Lost(l.now/86_400_000, func(r replica.LostRecord) bool {
			found = found || r.Reason == replica.LostToLaterEdit && r.Row.Version.Columns[0].Value.Integer == 2
			return true
		})
	}))
	if !found {
		t.Error("c has no record of the second edit, which nobody saw")
	}
}
