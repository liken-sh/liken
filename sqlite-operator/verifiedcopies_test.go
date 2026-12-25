package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// listedSince reports whether the agent listed the DatabaseCopies after a time.
func (m *machine) listedSince(at time.Time) bool {
	agent := m.agent.Load()
	agent.mu.Lock()
	defer agent.mu.Unlock()
	return agent.databases[mustUID(databaseUID)].census.at.After(at)
}

// TestADurableNodeThatTheAgentHasNotHeardOf has a program whose agent knows
// only the durable nodes of an earlier time. The API server knows the others.
func TestADurableNodeThatTheAgentHasNotHeardOf(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	late := newControlPlane(t)
	late.put("databases", aDatabase(firstSchema))
	late.put("endpointslices", w.slice())
	for name := range w.nodes {
		late.put("nodes", aNode(name, strings.HasSuffix(name, "-keeper")))
	}
	a.api = late
	for _, m := range w.nodes {
		m.start().use()
	}
	a.becomesWhole()
	b.becomesWhole()
	d, e := w.add("d-keeper"), w.add("e-keeper")
	w.net.split([]string{"a", "b-keeper", "c-keeper"}, []string{"d-keeper", "e-keeper"}, true)
	d.start().use()
	e.start().use()
	for _, m := range []*machine{d, e} {
		late.put("nodes", aNode(m.name, true))
		eventually(t, m.name+" has its object", func() bool { _, exists := w.api.copies(t)[m.name]; return exists })
		late.put("databasecopies", w.api.copies(t)[m.name])
	}
	d.notify().durable(d.set("durable-on-d-and-e", 7))
	asks, asked := a.notify(), time.Now()
	asks.catchUp()
	eventually(t, "a has a list from after the question", func() bool { return a.listedSince(asked) })
	asks.staysOpen("d and e confirmed an edit that a does not have")
	late.setAway(true)
	asks.staysOpen("no list says that d and e are gone")
}

// TestADatabaseCopyThatWasDeletedWhileTheMachineWasOff deletes the object of b,
// which says that its copy is gone. b boots, and reaches only a.
//
// The rule ends where the machine was not off. When a node only loses the API
// server and somebody deletes its DatabaseCopy or its Node then, its agent goes
// on to confirm edits, and nobody waits for them. No agent can see that and also
// work through an outage of the API server.
func TestADatabaseCopyThatWasDeletedWhileTheMachineWasOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper", "d-keeper")
	a, b, c := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	b.stop()
	w.api.remove("databasecopies", w.api.copies(t)[b.name].Name)
	w.net.split([]string{a.name, b.name}, []string{c.name, "d-keeper"}, true)
	cut := newControlPlane(t)
	cut.setAway(true)
	b.api, b.boot = cut, "boot-2"
	b.start()
	asks := a.notify()
	asks.wait(a.set("confirmed", 5))
	asks.staysOpen("b does not know whether its copy counts")

	b.stop()
	b.api = w.api
	b.start()
	asks.isDurable()
	_, exists := w.api.copies(t)[b.name]
	equal(t, exists, true)
	w.net.split([]string{a.name, b.name}, []string{c.name, "d-keeper"}, false)
	c.notify().catchUp()
	c.sees("confirmed", 5)
}

// TestNoListOfThePeersIsNotAnEmptyOne has an agent that starts again in the same
// boot, with no API server and no peer in reach. It knows b and c only from the
// saved list of the peers.
func TestNoListOfThePeersIsNotAnEmptyOne(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, saved string }{
		{"the list is there", ""},
		{"the list cannot be read", "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "a", "b-keeper", "c-keeper")
			a, b, c := w.nodes["a"], w.nodes["b-keeper"], w.nodes["c-keeper"]
			for _, m := range w.nodes {
				m.start()
			}
			a.use()
			a.becomesWhole()
			list := a.path("state/peers.json")
			eventually(t, "the list has the three nodes", func() bool {
				saved, _ := os.ReadFile(list)
				return strings.Count(string(saved), "Node") == 3
			})
			a.stop()
			if tc.saved != "" {
				check(t, os.WriteFile(list, []byte(tc.saved), 0o600))
			}
			b.use()
			c.use()
			b.notify().durable(b.set("durable", 5))
			cut := newControlPlane(t)
			cut.setAway(true)
			a.api = cut
			w.net.split([]string{a.name}, []string{b.name, c.name}, true)
			a.start()
			asks := a.notify()
			asks.catchUp()
			asks.staysOpen("b and c confirmed an edit that a does not have")
		})
	}
}
