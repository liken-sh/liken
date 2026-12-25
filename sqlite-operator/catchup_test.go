package main

import (
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func (s *socket) catchUp() { s.t.Helper(); s.send(`{"catchUp":{}}`) }

func (s *socket) caughtUp() {
	s.t.Helper()
	if n := s.answer(); n.CaughtUp == nil || !*n.CaughtUp {
		s.t.Fatalf("the request ended with %+v", n)
	}
}

// staysOpen is the one place where a test waits for nothing to happen.
func (s *socket) staysOpen(why string) {
	s.t.Helper()
	n, err := s.next(300 * time.Millisecond)
	if limit, ok := err.(net.Error); !ok || !limit.Timeout() {
		s.t.Fatalf("got %+v, %v, want no answer because %s", n, err, why)
	}
}

// saved is what the disk says about a copy, whatever its agent knows.
func (m *machine) saved() facts {
	var f facts
	data, _ := os.ReadFile(state(m.path("state")).savedFile(mustUID(databaseUID)))
	json.Unmarshal(data, &f)
	return f
}

// changeSaved changes what the agent saved, while it does not run.
func (m *machine) changeSaved(change func(*facts)) {
	m.w.t.Helper()
	f := m.saved()
	change(&f)
	check(m.w.t, state(m.path("state")).save(f))
	os.Remove(m.path("run/" + databaseUID + ".upkeep.json")) // It would count more.
}

func mustUID(s string) uid {
	u, err := parseUID(s)
	if err != nil {
		panic(err)
	}
	return u
}

func (m *machine) becomesWhole() {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" is whole", func() bool { return m.saved().Whole })
}

func aCatchUp(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	others := []string{"a", "c-keeper", "d-keeper"}
	w.net.split([]string{"b-keeper"}, others, true)
	a.notify().durable(a.set("caught", 3))
	asks := b.notify()
	asks.catchUp()
	asks.staysOpen("no other durable copy is in reach")
	equal(t, b.position("caught"), -1)
	b.hasCondition(sqlite.CaughtUp, "False", "c-keeper, d-keeper")
	w.net.split([]string{"b-keeper"}, others, false)
	asks.caughtUp()
	equal(t, b.position("caught"), 3)
	b.hasCondition(sqlite.CaughtUp, "True", "")
}

// Two of three durable copies always include one that confirmed the edit, so
// one that is away does not hold up the answer.
func anOverlap(t *testing.T, w *world) {
	b, d := w.nodes["b-keeper"], w.nodes["d-keeper"]
	d.stop()
	asks := b.notify()
	asks.catchUp()
	asks.caughtUp()
	d.start().becomesWhole()
}

// wipe takes the copy off the disk while the agent is stopped.
func (m *machine) wipe() {
	m.w.t.Helper()
	m.stop()
	check(m.w.t, os.RemoveAll(m.copyDir()))
}

// aWipedCopy has an edit that is durable on b and d. b loses its disk and d
// is away, so b and c together prove nothing, although they are two of three.
func aWipedCopy(t *testing.T, w *world, who string) {
	a, b, d := w.nodes["a"], w.nodes["b-keeper"], w.nodes["d-keeper"]
	a.stop()
	w.net.split([]string{"c-keeper"}, []string{"b-keeper", "d-keeper"}, true)
	id := "wiped-" + who
	b.notify().durable(b.set(id, 3))
	d.stop()
	b.wipe()
	b.start().use()
	w.net.split([]string{"c-keeper"}, []string{"b-keeper", "d-keeper"}, false)
	asks := w.nodes[who].notify()
	asks.catchUp()
	asks.staysOpen("only the node that is away has the edit")
	equal(t, b.saved().Whole, false)
	b.hasCondition(sqlite.CaughtUp, "False", "d-keeper")
	d.start()
	asks.caughtUp()
	equal(t, w.nodes[who].position(id), 3)
	a.start()
	b.becomesWhole()
}

// TestAMarkOfAWholeCopy has a copy that can only catch up when the other
// durable one is there.
func TestAMarkOfAWholeCopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	scenarios := []scenario{{"a node that is away could have a copy", func(t *testing.T, w *world) {
		w.api.put("databasecopies", aReportOf(b.name))
		a.start().use()
		asks := a.notify()
		asks.catchUp()
		asks.staysOpen("b could have a copy")
		b.start()
		asks.caughtUp() // It says that it has none.
		b.use().becomesWhole()
		// Without its header, a file is believed only when it has a row with
		// a checksum.
		b.set("first", 1)
		eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
	}}}
	for _, tc := range []struct {
		name  string
		harm  func()
		whole bool
	}{
		{"a reboot", func() { b.boot = "boot-2" }, true},
		{"another file in the place of the last one", func() {
			// The marks name the new file, as when an inode is used again.
			b.wipe()
			f := b.saved()
			schema, err := store.ReadSchema(t.Context(), firstSchema)
			check(t, err)
			s, err := store.Open(t.Context(), store.Options{Dir: b.copyDir(), Schema: schema, BootID: b.boot})
			check(t, err)
			check(t, s.Close())
			f.Inode = inodeOf(b.copyDir())
			check(t, state(b.path("state")).save(f))
		}, false},
		{"an older file", func() {
			check(t, store.Recorded{Dir: b.path("run"), Name: databaseUID, BootID: b.boot}.Write(1000))
		}, false},
	} {
		scenarios = append(scenarios, scenario{tc.name, func(t *testing.T, w *world) {
			a.stop()
			b.stop()
			tc.harm()
			b.start().use()
			equal(t, b.saved().Whole, tc.whole)
			a.start()
			b.becomesWhole()
		}})
	}
	// An agent that dies at any step of a repair leaves a copy that is not
	// whole, and the next one ends the repair.
	for _, step := range []string{"marked", "emptied"} {
		scenarios = append(scenarios, scenario{"a repair that ended when the copy was " + step, func(t *testing.T, w *world) {
			a.stop()
			b.stop()
			b.set(step, 5)
			b.breakHeader()
			b.crash = step
			b.died.Store(false)
			b.start()
			eventually(t, "the agent dies", b.died.Load)
			b.stop()
			equal(t, b.saved().Whole, false)
			b.crash = ""
			b.start().use()
			equal(t, b.saved().Whole, false)
			b.sees(step, 5)
			b.sees("first", 1)
			a.start()
			b.becomesWhole()
		}})
	}
	scenarios = append(scenarios, scenario{"saved facts that were cut short", func(t *testing.T, w *world) {
		a.stop()
		b.stop()
		check(t, os.Truncate(state(b.path("state")).savedFile(mustUID(databaseUID)), 20))
		b.start().use()
		equal(t, b.saved().Whole, false)
		w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)[b.name].Name, "SavedFactsUnreadable")
		b.sees("first", 1)
		a.start()
		b.becomesWhole()
	}})
	w.play(scenarios)
}
