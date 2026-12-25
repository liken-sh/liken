package simulate

import "github.com/liken-sh/liken/sqlite-operator/replica"

// importSeconds is how long an import goes on after the last fault, and importAnswer
// how long a program of the same node can wait for its own rows meanwhile.
const (
	importSeconds = 35
	importAnswer  = 25
	importRows    = 3 // in each second
)

// imports ends the faults and migrates each node, and then a program writes large rows faster than the links
// carry them, so the stream of the node never ends. Another program there writes a
// few rows and waits, and it has to get its answer while the import goes on. The import
// leaves those rows alone: with its large contents they may not fit into one push.
func (w *World) imports(s Step) {
	w.repairLinks()
	for j, n := range w.nodes { // a peer without the table of a row refuses it
		for n.schema < len(Schemas)-1 {
			w.do(Step{Kind: "migrate", Node: j})
		}
	}
	i := s.Node
	if w.nodes[i].store == nil || w.Failure != "" {
		return
	}
	asked := uint64(0)
	for second := range importSeconds {
		for k := range importRows {
			w.write(i, Step{Kind: "large", Node: i, A: k, B: second})
			w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(i)) })
		}
		if second == importSeconds-importAnswer {
			w.press(i, s)
			asked = w.waits
		}
		w.deliverSome(importRows - 1)
		w.now += 1_000
		w.ticks()
		w.Stats["seconds of an import"]++
		if w.Failure != "" {
			return
		}
	}
	if p, open := w.nodes[i].asked[asked]; open && p.from < p.through && w.waiting(asked) >= 0 {
		w.violate("starved", "a program of node %d has no answer for its own rows after %d seconds, while an import goes on", i, importAnswer)
	}
}

// press commits one or two small rows of a program that asks at once. Each one has its
// own key.
func (w *World) press(i int, s Step) {
	n := w.nodes[i]
	p := program{site: w.state(i).Site, from: w.seq(i)}
	for x := range 1 + s.A%(Keys-plays) {
		k := plays + (s.B+x)%(Keys-plays)
		if id := w.write(i, Step{Kind: "write", Node: i, A: k, B: s.A/3 + x}); id != 0 {
			p.edits = append(p.edits, id)
		}
	}
	p.through = w.seq(i)
	n.asks = append([]program{p}, n.asks...)
	w.ask(i)
}

// deliverSome delivers the first messages of each link.
func (w *World) deliverSome(each int) {
	type way struct {
		from, to int
		bulk     bool
	}
	sent := map[way]int{}
	for x := 0; x < len(w.net) && w.Failure == ""; {
		f := w.net[x]
		if at := (way{f.from, f.to, f.bulk}); sent[at] < each {
			sent[at]++
			w.net = append(w.net[:x:x], w.net[x+1:]...)
			w.deliver(f)
		} else {
			x++
		}
	}
}
