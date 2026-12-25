package replica_test

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// A year of edits of few rows, with no damage at all: rows that every node writes
// in turn, so their histories are cut, deleted rows, edits that lose and whose lost
// records are too old, and a new schema. A program that asks for its own edit, at
// once or a year later, must not hear that it left no trace.
func TestNoEditOfALongLifeIsMissed(t *testing.T) {
	type asked struct {
		name          string
		from, through int64
	}
	l := newLab(t, "a", "b", "c")
	l.connectAll()
	l.deliver()
	random := rand.New(rand.NewPCG(1, 2))
	var all []asked
	id := uint64(0)
	unnamed := func(when string, name string, from, through int64) int {
		t.Helper()
		n := l.nodes[name]
		got := slices.IndexFunc(n.answers, func(a replica.Answer) bool { return a.ID == id })
		if got < 0 || n.answers[got].Err != nil {
			t.Fatalf("%s: no answer to %s for the edits over %d through %d: %+v", when, name, from, through, n.answers)
		}
		return n.answers[got].Unnamed
	}
	for i := range 4_000 {
		name := l.names[random.IntN(3)]
		if i == 2_000 {
			for _, n := range l.nodes {
				l.must(n.disk.Migrate(len(simulate.Schemas) - 1))
			}
		}
		// The node c is alone for a month and a half, and writes all the time.
		alone := i >= 1_000 && i < 1_500
		if i == 1_000 {
			l.cut("c", "a", "b")
		}
		if i == 1_500 {
			l.join("c", "a", "b")
			l.deliver()
		}
		from := l.state(name).Seq
		for range 1 + random.IntN(3) {
			columns := []replica.Column{{Name: "position", Value: value(int64(i))}}
			dead := random.IntN(4) == 0
			if dead {
				columns = nil
			}
			_, err := l.nodes[name].disk.Edit(l.now, play(int64(random.IntN(3))), dead, columns)
			l.must(err)
		}
		if through := l.state(name).Seq; through > from {
			id++
			all = append(all, asked{name, from, through})
			l.wait(name, id, from)
			if random.IntN(3) > 0 { // else the next edit of another node is concurrent
				l.deliver()
				if alone && name == "c" {
					continue // its answers come later
				}
				if got := unnamed("at once", name, from, through); got != 0 {
					t.Fatalf("the edits over %d through %d of %s: %d with no name", from, through, name, got)
				}
			}
		}
		l.tick(int64(random.IntN(365*day/2_000 + 1)))
	}
	l.deliver()
	for name, n := range l.nodes {
		if len(n.answers) < 1_000 || slices.ContainsFunc(n.answers, func(a replica.Answer) bool { return a.Err != nil || a.Unnamed > 0 }) {
			t.Errorf("%s has %d answers, and one of them has an error or counts an edit with no name", name, len(n.answers))
		}
	}
	for _, name := range l.names {
		l.start(name)
	}
	l.connectAll()
	l.deliver()
	late := 0
	for _, w := range all {
		id++
		l.nodes[w.name].answers = nil
		l.take(w.name)(l.nodes[w.name].copy.Wait(l.now, id, l.state(w.name).Site, w.from, w.through))
		l.deliver()
		late += unnamed("a year later", w.name, w.from, w.through)
	}
	if late != 0 {
		t.Errorf("a year later the answers count %d edits with no name, want 0 of %d", late, len(all))
	}
	for _, name := range l.names {
		id++
		l.nodes[name].answers = nil
		l.wait(name, id, 0)
		l.deliver()
		if got := unnamed("everything", name, 0, 0); got != 0 {
			t.Errorf("an answer about every edit of %s counts %d with no name, want 0 of %d", name, got, l.state(name).Seq)
		}
	}
}

// dropped is a store whose tables are gone since a migration.
type dropped struct{ replica.Store }

type droppedTx struct{ replica.Tx }

func (s dropped) View(f func(replica.Tx) error) error {
	return s.Store.View(func(tx replica.Tx) error { return f(droppedTx{tx}) })
}

func (droppedTx) Row(replica.Key) (replica.Change, bool, error)  { return replica.Change{}, false, nil }
func (droppedTx) Changes(int64, func(replica.Change) bool) error { return nil }
func (droppedTx) Knows(replica.Row) bool                         { return false }

// The table of an edit is dropped while its program waits. The edit is gone because
// somebody wanted that, and not by damage.
func TestAnAnswerCountsNoEditOfADroppedTable(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	store := &switched{Store: l.nodes["a"].store}
	l.nodes["a"].copy = l.openOn("a", store)
	l.take("a")(l.nodes["a"].copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "c", Durable: true}}))
	l.connectAll()
	l.wait("a", 1, 0)
	l.sent = l.deliverBut(func(s sent) bool { return s.to == "a" && l.position("b", 1) == 1 })
	store.Store = dropped{store.Store}
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 1 || got[0].Err != nil || got[0].Unnamed != 0 {
		t.Errorf("got the answers %+v, want one that counts nothing", got)
	}
}

type switched struct{ replica.Store }
