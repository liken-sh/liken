package main

import "testing"

// TestACopyWithoutItsObjectDoesNotCountItself has a Database with one durable
// copy, so the copy of the program is enough. No other node waits for a copy
// whose DatabaseCopy does not exist, so it cannot be the one.
func TestACopyWithoutItsObjectDoesNotCountItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "c-keeper")
	a, c := w.nodes["a-keeper"], w.nodes["c-keeper"]
	d := aDatabase(firstSchema)
	d.Spec.Durable.Copies = 1
	w.api.put("databases", d)
	c.start().use()
	c.becomesWhole()
	w.api.refuseReports(true)
	a.start().use()
	asks := a.notify()
	asks.wait(a.set("alone", 5))
	asks.staysOpen("no other node knows of the copy")
	w.net.split([]string{a.name}, []string{c.name}, true)
	w.api.refuseReports(false)
	asks.isDurable() // Its own copy counts now, and no other one confirmed.
	w.net.split([]string{a.name}, []string{c.name}, false)
	c.notify().catchUp()
	c.sees("alone", 5)
}
