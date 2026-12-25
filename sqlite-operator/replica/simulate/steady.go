package simulate

import "github.com/liken-sh/liken/sqlite-operator/replica"

// steadySeconds is how long the others write after a node started again. A comparison can
// first owe an answer for 30 seconds, and a row of an earlier site waits as long for the
// next one. After that, steadyAway more seconds follow.
const (
	steadySeconds = 65
	steadyAway    = 10
)

// steady ends the faults, and then a node that was away with an edit starts again, so it
// sends that edit with a site that it no longer has. Two others write to the same row each
// second, so one of the two edits loses. After a while, each node has to say all the time
// that it can be away.
func (w *World) steady(s Step) {
	w.repairLinks()
	i := s.Node
	w.deliverAll()
	// Every link is new, because a comparison that got no answer waits for up to 80 seconds.
	for a := range w.nodes {
		for b := range w.nodes {
			if a != b {
				w.disconnect(a, b)
			}
		}
	}
	w.write(i, Step{Kind: "write", Node: i, A: s.A, B: s.A / Keys})
	w.damage(Step{Kind: "power", Node: i}, i)
	w.joinAll()
	for second := range steadySeconds + steadyAway {
		for x := range 2 {
			writer := (i + 1 + (second+x)%(Nodes-1)) % Nodes
			w.write(writer, Step{Kind: "write", Node: writer, A: second, B: 1 + (second+x)%4})
			w.event(writer, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(writer)) })
		}
		w.deliverAll()
		w.now += 1_000
		w.ticks()
		w.deliverAll()
		w.Stats["seconds after a node started again"]++
		if w.Failure != "" {
			return
		}
		for j, n := range w.nodes {
			if second < steadySeconds || !w.canLeave(j) {
				continue
			}
			evict, err := n.copy.SafeToEvict()
			w.must(err)
			if !evict {
				w.violate("never-away", "node %d does not say after %d seconds that it can be away, while others write", j, second)
				return
			}
		}
	}
}

// canLeave reports whether enough other durable copies can take each row of a node.
func (w *World) canLeave(i int) bool {
	able := 0
	for j := range w.nodes {
		if j != i && w.counts(j) && w.schemaOf(j) >= w.schemaOf(i) {
			able++
		}
	}
	return able >= w.copies
}
