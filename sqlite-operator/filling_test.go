package main

import (
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// holds keeps the copy from doing anything until the test calls the function that it
// gives back. The agent goes on, and its links stay.
func (m *machine) holds() (release func()) {
	waits, done := make(chan struct{}), make(chan struct{})
	m.ask(func(*live) error { close(waits); <-done; return nil })
	<-waits
	release = sync.OnceFunc(func() { close(done) })
	m.w.t.Cleanup(release)
	return release
}

// TestACopyThatFillsFromOneThatFills has a new copy that reaches only a durable one that
// lost its disk. The rows are on the node that is away.
func TestACopyThatFillsFromOneThatFills(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper", "new")
	a, b, c, late := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"], w.nodes["new"]
	for _, m := range []*machine{a, b, c} {
		m.start().use()
	}
	for _, m := range []*machine{a, b, c} {
		m.becomesWhole()
	}
	a.stop()
	c.notify().durable(c.set("one", 1))
	c.stop()
	b.wipe()
	b.start().use()
	late.start().use()
	eventually(t, "the new copy has compared with b", func() bool { done, _ := late.compared(b.name); return done })
	equal(t, late.shows().ready, false)
	late.hasCondition(sqlite.Ready, "False", "Filling")
	equal(t, late.position("one"), -1)
	equal(t, late.saved().Filled, false)
	c.start()
	late.hasCondition(sqlite.Ready, "True", "Compared")
	equal(t, late.position("one"), 1)
}

// TestWhichComparisonsCount has a copy that opens at the minute 0.
func TestWhichComparisonsCount(t *testing.T) {
	type compared struct {
		peer        string
		begun, ends float64 // in minutes
		whole       bool
		left        int // the rows that it left out
	}
	durable := map[string]bool{"a": true, "b": true, "tv": false}
	for _, tc := range []struct {
		name  string
		peers map[string]bool
		whole bool // the copy itself
		all   []compared
		ready int // which of them makes the copy ready, from 1, or 0
	}{
		{"a short one", durable, false, []compared{{"a", 0.1, 1, true, 0}}, 1},
		// The durable copies are whole from a time when the database was nearly empty.
		// The writer is a, and the import comes to b and to this copy as pushes.
		{"a slow node beside an import", durable, false, []compared{{"tv", 0.1, 0.2, false, 0}, {"b", 0.2, 23.5, true, 0}, {"tv", 0.2, 23.6, false, 0}, {"a", 0.2, 25, true, 0}, {"b", 23.6, 26, true, 0}}, 5},
		{"every one is long, with one peer", durable, false, []compared{{"a", 0.1, 5, true, 0}, {"a", 5, 8, true, 0}}, 2},
		{"one that began at the end of a long one with another peer", durable, false, []compared{{"a", 0.1, 5, true, 0}, {"b", 5, 30, true, 0}}, 2},
		{"one that began before the end of a long one", durable, false, []compared{{"a", 0.1, 5, true, 0}, {"b", 4.9, 7, true, 0}}, 0},
		{"a durable copy that fills", durable, false, []compared{{"a", 0.1, 0.2, false, 0}, {"a", 1, 1.1, true, 0}}, 2},
		{"a long one with a durable copy that fills", durable, false, []compared{{"a", 0.1, 5, false, 0}, {"b", 5, 8, true, 0}, {"b", 8, 11, true, 0}}, 3},
		{"no durable copy has everything", durable, false, []compared{{"a", 0.1, 0.2, false, 0}, {"b", 0.1, 0.3, false, 0}}, 2},
		{"only this copy has everything", durable, true, []compared{{"a", 0.1, 0.2, false, 0}}, 1},
		{"a row that the peer cannot send", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"a", 0.4, 0.5, true, 1}}, 2},
		{"the row is there the second time", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"a", 0.4, 0.5, true, 0}}, 2},
		{"two at one time", durable, false, []compared{{"a", 0.1, 0.5, true, 1}, {"a", 0.4, 0.6, true, 1}}, 0},
		{"two peers leave out a row", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"b", 0.4, 0.5, true, 1}}, 0},
		{"the peer lost something, and leaves out a row", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"a", 0.4, 0.5, false, 1}, {"a", 0.7, 0.8, true, 1}}, 3},
		{"the two are not in a row", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"a", 0.4, 0.5, false, 0}, {"a", 0.7, 0.8, true, 1}}, 0},
		{"two long ones that leave out a row", durable, false, []compared{{"a", 0.1, 5, true, 1}, {"a", 5.2, 9, true, 1}}, 2},
		{"a short one and long ones that leave out a row", durable, false, []compared{{"a", 0.1, 0.2, true, 1}, {"a", 0.4, 5, true, 1}, {"a", 5.2, 9, true, 1}}, 3},
		{"no other durable copy, and a peer that lost something", map[string]bool{"tv": false}, false, []compared{{"tv", 0.1, 0.2, false, 1}, {"tv", 0.4, 0.5, false, 1}, {"tv", 0.7, 0.8, true, 1}}, 3},
		{"no other durable copy, and two long ones that leave out a row", map[string]bool{"tv": false}, false, []compared{{"tv", 0.1, 5, true, 1}, {"tv", 5.2, 9, true, 1}}, 2},
		{"one that leaves out a row takes nothing back", map[string]bool{"tv": false, "pc": false}, false, []compared{{"tv", 0.1, 0.2, true, 0}, {"tv", 0.3, 0.4, true, 1}, {"pc", 0.1, 0.5, true, 0}}, 3},
		{"no other durable copy", map[string]bool{"tv": false, "pc": false}, false, []compared{{"tv", 0.1, 5, true, 0}, {"pc", 0.1, 0.2, true, 0}, {"tv", 5, 10, true, 0}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &live{clock: &clock{}, wants: &wants{facts: facts{Peers: tc.peers, Whole: tc.whole}},
				d: &database{log: slog.New(slog.DiscardHandler), agent: &nodeAgent{cfg: agentConfig{Pace: agentPace{}.orDefaults()}}}}
			l.catching = newCatching(l)
			at := func(minutes float64) int64 { return int64(minutes * 60_000) }
			ready := 0
			for i, c := range tc.all {
				l.clock.last = at(c.ends)
				l.catching.compared(replica.Compared{Peer: c.peer, Begun: at(c.begun), Complete: c.left == 0, Whole: c.whole, Rows: c.left})
				if is, _ := l.filling.ready(l.catching, false); is && ready == 0 {
					ready = i + 1
				}
			}
			equal(t, ready, tc.ready)
		})
	}
}

// TestLongComparisons has a copy whose every comparison takes too long, and another that
// writes all the time. The second one makes the copy ready, and nothing takes that back.
func TestLongComparisons(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
	a, b, c := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	defer a.writesAllTheTime()()
	b.stop()
	c.wipe()
	w.pace.Fresh = time.Nanosecond
	// The kubelet replaces the agents of a DaemonSet one after the other, and waits for
	// this probe. The disruption budget and the Database wait for the keeper.
	b.start()
	eventually(t, "the agent is ready", func() bool { return b.agentReady() == nil })
	b.keeperBecomesReady()
	c.start().use()
	eventually(t, "the new copy is ready", func() bool { return c.shows().ready })
	c.keeperBecomesReady()
	for range 3 {
		again := make(chan error)
		c.ask(func(l *live) error { again <- l.compare(a.name); return nil })
		check(t, <-again)
		before := c.comparedAt(a.name)
		eventually(t, "another long comparison ends", func() bool { return c.comparedAt(a.name) > before })
		equal(t, c.shows().ready, true)
	}
}

// TestTheSecondComparison is asked for by the copy itself. This one is whole and not
// durable, so nothing else in it asks, and it has only one node to compare with.
func TestTheSecondComparison(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "tv")
	tv := w.nodes["tv"]
	w.nodes["a-keeper"].start().use()
	tv.start().use().becomesWhole()
	tv.stop()
	w.pace.Fresh = time.Nanosecond
	tv.start().use()
	eventually(t, "the restarted copy is ready", func() bool { return tv.shows().ready })
}

// comparedAt is the begin of the last comparison with the peer that counts.
func (m *machine) comparedAt(peer string) int64 {
	at := make(chan int64)
	m.ask(func(l *live) error { at <- l.catching.done[peer]; return nil })
	return <-at
}

// writesAllTheTime makes a program write until the end.
func (m *machine) writesAllTheTime() (end func()) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if _, err := m.trySet(fmt.Sprintf("while-others-start-%d", i), i); err != nil {
					m.w.t.Error(err)
				}
			}
		}
	}()
	return func() { close(stop); <-stopped }
}

// TestAWholeCopyNeedsNoWholeOne opens again beside one that lost its disk, while a third
// is away. It is the only one that has everything, so it has nothing to wait for.
func TestAWholeCopyNeedsNoWholeOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
	a, b, c := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	c.stop()
	b.wipe()
	a.stop()
	b.start().use()
	a.start().use()
	// The object can still have the condition from before.
	eventually(t, "a is ready", func() bool { return a.shows().ready })
	equal(t, b.saved().Whole, false)
	equal(t, a.saved().Whole, true)
}

// TestACopyThatWaitsForNodesThatSend tells a person to look at a machine only when one is
// away.
func TestACopyThatWaitsForNodesThatSend(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
	w.pace.Late = time.Second // The links need a moment.
	a, b, c := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	a.start().use()
	b.start().use()
	a.becomesWhole()
	b.becomesWhole()
	release := a.holds()
	releaseB := b.holds()
	c.start().use()
	c.hasCondition(sqlite.CaughtUp, "False", "Comparing The copy still compares its rows with the durable copies on these nodes, which are connected: a-keeper, b-keeper")
	for _, e := range w.api.events.About("DatabaseCopy", sqlite.CopyName("progress", c.name)) {
		if e.Reason == "Comparing" {
			equal(t, e.Type, "Normal")
		}
	}
	release()
	releaseB()
	c.hasCondition(sqlite.CaughtUp, "True", "")
}

// TestARowThatTheOnlyDurableCopyCannotSend is there, because a program turned off the
// triggers, which refuse such a row. The copy says how many rows are left out.
func TestARowThatTheOnlyDurableCopyCannotSend(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "new")
	a, late := w.nodes["a-keeper"], w.nodes["new"]
	a.start().use().becomesWhole()
	a.set("large", 1)
	check(t, a.withoutTriggers("UPDATE plays SET position = hex(randomblob(600000)) WHERE id = 'large'"))
	a.set("one", 1)
	late.start().use()
	late.hasCondition(sqlite.Ready, "True", "Compared")
	equal(t, late.position("one"), 1)
	late.saysLeftOut(a.name, 1)
}

// TestTheOnlyDurableCopyRefusedTheSchema has an accepted schema without the table of the
// durable copy, as after somebody wrote the status by hand. A new copy can take it, and
// the durable one never takes the rows of the new table.
func TestTheOnlyDurableCopyRefusedTheSchema(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "tv")
	a, tv := w.nodes["a-keeper"], w.nodes["tv"]
	a.start().use().becomesWhole()
	w.api.put("databases", aDatabase("CREATE TABLE films (id TEXT NOT NULL PRIMARY KEY);"))
	a.hasCondition(sqlite.Ready, "False", "SchemaRefused")
	tv.start().use()
	check(t, tv.exec("INSERT INTO films(id) VALUES ('one'), ('two')"))
	tv.stop()
	tv.start().use()
	eventually(t, "tv is ready", func() bool { return tv.shows().ready })
	tv.saysLeftOut(a.name, 2)
}

func (m *machine) saysLeftOut(peer string, rows int64) {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" says how many rows are left out", func() bool {
		return slices.ContainsFunc(m.api.copies(m.w.t)[m.name].Status.Comparisons, func(c sqlite.Comparison) bool {
			return c.Peer == peer && !c.Complete && c.DifferingRows == rows
		})
	})
}
