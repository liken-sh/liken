package simulate

import "github.com/liken-sh/liken/sqlite-operator/replica"

// busySeconds is how long a program can wait after the last fault. The times
// between two comparisons that are not complete double from 5 seconds, and a peer
// can first owe an answer for 30, so this is at most five comparisons.
const busySeconds = 120

// busy ends the faults, and then a program of another node writes each second. The
// waits that are open have to end. On each node, one for everything begins before the
// faults end. When A is even, another one begins after that. It can hide what the first
// one would miss, because it starts a comparison itself.
// The schemas stay as they are, and so does damage that nobody found.
func (w *World) busy(s Step) {
	w.askForEverything()
	w.repairLinks()
	if s.A%2 == 0 {
		w.askForEverything()
	}
	last := w.waits
	for second := range busySeconds {
		if w.Failure != "" || w.waiting(last) < 0 {
			break
		}
		writer := second % Nodes
		w.write(writer, Step{Kind: "write", Node: writer, A: second, B: 1 + second%5})
		w.event(writer, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(writer)) })
		w.deliverAll()
		w.now += 1_000
		w.ticks()
		w.deliverAll()
		w.Stats["seconds of other writers"]++
	}
	if i := w.waiting(last); i >= 0 {
		w.violate("starved", "a program of node %d has no answer %d seconds after the last fault, while others write", i, busySeconds)
	}
}

func (w *World) repairLinks() {
	clear(w.cut)
	w.calm()
	for i, n := range w.nodes {
		w.register(i, true)
		if n.full {
			n.full = false
			w.boot(i)
		}
		for j := range w.nodes {
			if j != i && n.apart[j] {
				w.connect(i, j)
			}
		}
	}
}

func (w *World) askForEverything() {
	for i, n := range w.nodes {
		if n.store != nil {
			seq := w.seq(i)
			n.asks = append([]program{{site: n.site, from: seq, through: seq, again: true, reread: true}}, n.asks...)
			w.ask(i)
		}
	}
}

// waiting is a node on which a wait through the number last is open, and enough
// durable copies can take the rows of the node, or -1.
func (w *World) waiting(last uint64) int {
	for i, n := range w.nodes {
		able := 0
		for j, m := range w.nodes {
			if w.counts(j) && m.store != nil && w.schemaOf(j) >= w.schemaOf(i) {
				able++
			}
		}
		for id := range n.asked {
			if id <= last && able >= w.copies {
				return i
			}
		}
	}
	return -1
}

// schemaOf is the schema that the file of a node has. A disk that lied can have an
// older one than node.schema after a power cut.
func (w *World) schemaOf(i int) (schema int) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		rated := replica.Row{Key: keyOf(0), Version: replica.Version{Columns: []replica.Column{{Name: "rating"}}}}
		noted := replica.Row{Key: keyOf(Keys - 1), Version: replica.Version{Dead: true}}
		for newer, row := range []replica.Row{rated, noted} {
			if tx.Knows(row) {
				schema = newer + 1
			}
		}
		return nil
	}))
	return schema
}
