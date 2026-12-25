package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	soak     = flag.Duration("soak", 0, "how long TestSoak breaks a cluster of whole agents, and 0 for not at all")
	soakSeed = flag.Uint64("soak-seed", 0, "the seed of an earlier run, which gives the same order of faults and not the same timing")
)

// TestSoak breaks one node after another while programs write on all of
// them. At the end every copy is the same, and has each edit that was
// reported as durable.
func TestSoak(t *testing.T) {
	if *soak == 0 {
		t.Skip("give a time, such as -soak=5m")
	}
	seed := *soakSeed
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Logf("-soak-seed=%d", seed)
	pick := rand.New(rand.NewPCG(seed, 0))
	w := four(t)
	w.pace.CheckIndexes = 2 * time.Second // from the first restart of each agent
	names := []string{"a", "b-keeper", "c-keeper", "d-keeper"}
	var durable []string
	position := func(id string) (n int) { fmt.Sscanf(id, "row-%d", &n); return n }
	faults, writes := map[string]int{}, 0
	for end := time.Now().Add(*soak); time.Now().Before(end); {
		m := w.nodes[names[pick.IntN(len(names))]]
		others := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == m.name })
		healthy := w.nodes[others[pick.IntN(len(others))]]
		waits := healthy.notify()
		set := func(on *machine) (string, edits) {
			writes++
			id := fmt.Sprintf("row-%d", writes)
			return id, on.set(id, writes)
		}
		fault := []string{"restart", "reboot", "cut", "wipe", "damage", "rot"}[pick.IntN(6)]
		faults[fault]++
		set(healthy)
		if fault == "cut" {
			w.net.split([]string{m.name}, others, true)
			set(m)
		} else {
			// An edit that only this disk has goes with it, so send all.
			id, e := set(m)
			m.notify().durable(e)
			durable = append(durable, id)
			m.stop()
		}
		switch fault {
		case "reboot":
			m.boot = fmt.Sprintf("boot-%d", writes)
		case "wipe":
			m.wipe()
		case "damage":
			m.breakHeader()
		}
		for range pick.IntN(20) {
			id, e := set(healthy)
			waits.durable(e)
			durable = append(durable, id)
		}
		if fault == "cut" {
			w.net.split([]string{m.name}, others, false)
		} else {
			m.start()
			if fault == "wipe" {
				m.use()
			}
		}
		if fault == "rot" && len(durable) > 0 {
			eventually(t, m.name+" is ready", func() bool { return m.agentReady() == nil })
			m.spoil(durable[pick.IntN(len(durable))], -666)
			found := m.name + " found the damaged row"
			eventually(t, found, func() bool {
				m.scrubs() // The scrub that runs since the start can be past the row.
				return strings.Contains(m.scrape(), rowsFound+"1\n")
			})
		}
		m.becomesWhole()
		asks := m.notify()
		asks.catchUp()
		asks.caughtUp()
		for _, id := range durable[max(0, len(durable)-20):] {
			if got := m.position(id); got != position(id) {
				t.Fatalf("%s caught up after a %s and has %s = %d", m.name, fault, id, got)
			}
		}
	}
	count := func(m *machine) int { return m.number("SELECT count(*) FROM plays") }
	for _, m := range w.nodes {
		eventually(t, "every copy has as many rows as a", func() bool { return count(m) == count(w.nodes["a"]) })
		for _, id := range durable {
			if got := m.position(id); got != position(id) {
				t.Errorf("%s has %s = %d, and it was durable", m.name, id, got)
			}
		}
		m.hasMetric(doubtfulRows + "0")
	}
	t.Logf("%d rows, of which %d were reported as durable, and these faults: %v", writes, len(durable), faults)
}
