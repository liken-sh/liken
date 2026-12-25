package main

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// compared reports whether the comparison with the peer counts for the copy, and
// whether the copy is whole. Both come from the same turn.
func (m *machine) compared(peer string) (done, whole bool) {
	answer := make(chan [2]bool)
	m.ask(func(l *live) error {
		answer <- [2]bool{l.catching.done[peer] != 0, l.wants.facts.Whole}
		return nil
	})
	a := <-answer
	return a[0], a[1]
}

// TestASecondLoss has a copy that compares with one peer, loses another row, and then
// compares with the other peer. It needs the first one again, because that comparison
// says nothing about the second row.
func TestASecondLoss(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper", "c-keeper", "d-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	b, c, d := []string{"b-keeper"}, []string{"c-keeper"}, []string{"d-keeper"}
	m := w.nodes["b-keeper"]
	for _, id := range []string{"first", "second"} {
		m.notify().durable(m.set(id, 1))
		w.nodes["c-keeper"].sees(id, 1)
		w.nodes["d-keeper"].sees(id, 1)
	}
	comparesWith := func(peer string) {
		t.Helper()
		eventually(t, "b compared with "+peer, func() bool { done, _ := m.compared(peer); return done })
	}

	w.net.split(b, append(c, d...), true)
	m.spoil("first", 666)
	eventually(t, "b lost something", func() bool { return !m.saved().Whole })
	w.net.split(b, c, false)
	comparesWith(c[0])
	m.sees("first", 1)

	w.net.split(b, c, true)
	m.spoil("second", 666)
	eventually(t, "the comparison with c does not count any more", func() bool { done, _ := m.compared(c[0]); return !done })
	w.net.split(b, d, false)
	comparesWith(d[0])
	m.sees("second", 1)
	_, whole := m.compared(d[0]) // This turn comes after the one that ended the comparison.
	equal(t, whole, false)

	w.net.split(b, c, false)
	m.becomesWhole()
}

// TestALossWithoutAnAlert has a copy whose core says only that it is not whole.
func TestALossWithoutAnAlert(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	b := w.nodes["b-keeper"]
	w.net.split([]string{"b-keeper"}, []string{"c-keeper"}, true)
	b.ask(func(l *live) error { return l.event(replica.Output{NotWhole: true}, nil) })
	eventually(t, "the agent knows it", func() bool { return !b.saved().Whole })
	w.net.split([]string{"b-keeper"}, []string{"c-keeper"}, false)
	b.becomesWhole()
}
