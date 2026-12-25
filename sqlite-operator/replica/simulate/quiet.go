package simulate

import (
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// quiet is a moment in which nobody writes, so the copies announce what they
// have, and then something happens to a durable node that announced. Before it, a
// last row comes to that node, or to one of the others too late. The random steps
// alone seldom put these in this order.
func (w *World) quiet(s Step) {
	x := s.Node % w.durable
	y := (x + 1 + s.A%(Nodes-1)) % Nodes
	z := (x + 1 + (s.A+1+s.A/3%2)%(Nodes-1)) % Nodes
	w.Stats["quiet moments"]++
	w.calm()
	w.joinAll()
	w.deliverAll()
	compared, before := s.B%2 == 0, s.B/2%2 == 0
	late := func(f flight) bool { return f.from == y && f.to == z }
	if compared {
		// The row comes with the answer to a comparison, which then stops.
		w.disconnect(x, y)
		w.disconnect(y, x)
	}
	id := w.write(y, Step{Kind: "write", Node: y, A: s.A / 6, B: 1 + s.B/12})
	if compared {
		w.connect(x, y)
		w.connect(y, x)
		push := func(f flight) bool { return f.from == y && f.to == x && f.push }
		for range 1000 {
			at := slices.IndexFunc(w.net, func(f flight) bool { return !push(f) })
			if at >= 0 && w.first(at) != at {
				break // it would overtake the push
			}
			if at < 0 || id == 0 || w.nodes[x].view.rows[w.oracle.edits[id].key] == id {
				break
			}
			w.deliverAt(at)
		}
		w.net = slices.DeleteFunc(w.net, func(f flight) bool { return f.from == x || f.to == x })
	} else {
		w.event(y, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(y)) })
	}
	held := w.deliverBut(late)
	for _, wait := range []int64{1_000, 2_000} {
		w.now += wait
		w.ticks()
	}
	said := func(f flight) bool { return f.announce && f.from == x }
	fault := Step{Kind: []string{"power", "wipe", "kill"}[s.B/4%3], Node: x}
	if before {
		for at := slices.IndexFunc(w.net, said); at >= 0 && w.Failure == ""; at = slices.IndexFunc(w.net, said) {
			w.deliverAt(at)
		}
		w.damage(fault, x)
	} else {
		var old []flight
		if w.loose {
			old = slices.DeleteFunc(slices.Clone(w.net), func(f flight) bool { return !said(f) })
			w.net = slices.DeleteFunc(w.net, said)
		}
		w.damage(fault, x)
		// The next life of x hears from z at first, and not from y.
		others := w.deliverBut(func(f flight) bool { return late(f) || f.from == x && f.to == y || f.from == y && f.to == x })
		w.net = append(held, old...)
		for range len(w.net) {
			w.deliverAt(0)
		}
		w.net = append(w.net, others...)
	}
	w.report(z)
}

// joinAll makes every link that is down.
func (w *World) joinAll() {
	clear(w.cut)
	for i, n := range w.nodes {
		for j := range w.nodes {
			if j != i && n.apart[j] {
				w.connect(i, j)
			}
		}
	}
}

func (w *World) deliverAt(x int) {
	if w.Failure != "" || x >= len(w.net) {
		return
	}
	x = w.first(x)
	f := w.net[x]
	w.net = slices.Delete(w.net, x, x+1)
	w.deliver(f)
}

// deliverBut delivers the messages that keep does not name, and the answers to
// them, and takes the others out of the network.
func (w *World) deliverBut(keep func(flight) bool) (kept []flight) {
	for count := 0; len(w.net) > 0 && w.Failure == "" && count < 20_000; count++ {
		if keep(w.net[0]) {
			kept, w.net = append(kept, w.net[0]), slices.Delete(w.net, 0, 1)
			continue
		}
		w.deliverAt(0)
	}
	return kept
}
