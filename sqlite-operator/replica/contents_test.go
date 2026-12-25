package replica_test

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// TestWhatThePeersHaveChangesWithTheContents takes what the peers have at a
// moment, and then gives the copy something that only it has.
func TestWhatThePeersHaveChangesWithTheContents(t *testing.T) {
	for name, more := range map[string]func(l *lab){
		"nothing":            func(*lab) {},
		"an edit":            func(l *lab) { l.write("a", 2, value(2)); l.wake("a") },
		"a row of a peer":    func(l *lab) { l.write("b", 2, value(2)); l.wake("b"); l.deliver() },
		"a record of a loss": func(l *lab) { l.receiveLost("a", "b", 3) },
		"a new site":         func(l *lab) { l.take("a")(l.nodes["a"].copy.NewSite(l.now, 77)) },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			l.wake("a")
			l.connectAll()
			l.deliver()
			l.tick(5_000)
			l.deliver()
			held, ok, err := l.nodes["a"].copy.HeldElsewhere()
			l.must(err)
			if !ok || held != l.nodes["a"].copy.Contents() {
				t.Fatalf("got %+v and %v, want %+v and true", held, ok, l.nodes["a"].copy.Contents())
			}
			more(l)
			if same := held == l.nodes["a"].copy.Contents(); same != (name == "nothing") {
				t.Errorf("the contents are the same: %v", same)
			}
		})
	}
}

func TestTheSumOfTheLostRecordsIsTheOneOfTheStore(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	for v := range int64(3) {
		l.receiveLost("a", "b", v+5)
	}
	var sums []replica.Sum
	l.must(l.nodes["a"].store.View(func(tx replica.Tx) error {
		return tx.Lost(l.now/86_400_000, func(r replica.LostRecord) bool { sums = append(sums, r.Row.Sum()); return true })
	}))
	if got, want := replica.SumOf(slices.Values(sums)), l.nodes["a"].copy.Contents().Lost; len(sums) != 3 || got != want || got == (replica.Sum{}) {
		t.Errorf("got %x of %d records, want %x of 3", got, len(sums), want)
	}
}

// receiveLost gives a node the record of an edit that lost on a peer.
func (l *lab) receiveLost(name, from string, v int64) {
	l.t.Helper()
	lost := replica.Row{Key: play(1), Version: l.version(name, 1)}
	lost.Version.N += 1000
	lost.Version.Columns = []replica.Column{{Name: "position", Value: value(v)}}
	push := replica.Push{Chunk: 1, Lost: []replica.LostRecord{{Row: lost, Day: l.now / 86_400_000, Reason: replica.LostToLaterEdit}}}
	l.take(name)(l.nodes[name].copy.Receive(l.now, from, replica.Message{Session: 9, Body: push}))
}
