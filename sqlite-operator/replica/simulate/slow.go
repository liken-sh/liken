package simulate

import (
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// question is an AskRoot of a node: when it was asked, and when the peer sent the
// answer that came back, or zero. A comparison begins and ends with one.
type question struct {
	peer, asked, told int
}

// checkWhole checks what a comparison says about its peer: that it lost nothing between
// its first answer and its last one. It can be whole again by the last one, and an
// answer in between lacked an edit.
func (w *World) checkWhole(i, peer int, begin claim, r replica.Compared) {
	n := w.nodes[i]
	var told []int
	for request, q := range n.questions {
		if q.peer == peer {
			delete(n.questions, request)
			if q.asked >= begin.step && q.told != 0 {
				told = append(told, q.told)
			}
		}
	}
	if len(told) == 0 || !r.Whole {
		return
	}
	first, last := slices.Min(told), slices.Max(told)
	for _, lost := range w.nodes[peer].losses {
		// A copy can find a loss in the event of an answer, but after that answer. The
		// next answer then has it. After the last answer it takes nothing back.
		if first <= lost && lost < last {
			w.violate("false-whole", "node %d says that node %d lost nothing during their comparison, and it did", i, peer)
		}
	}
	if first < last {
		w.Stats["peers that lost nothing during a comparison"]++
	}
}

// slow is a comparison that takes so long that its peer loses a row and gets it back
// meanwhile. The random steps alone seldom put that inside of one comparison.
func (w *World) slow(s Step) {
	p := s.Node % w.durable
	i := (p + 1 + s.A%(Nodes-1)) % Nodes
	if !w.mayDamage(p) {
		return
	}
	w.Stats["slow comparisons"]++
	w.calm()
	w.joinAll()
	w.deliverAll()
	for j := range w.nodes {
		if j != i {
			w.disconnect(i, j)
			w.disconnect(j, i)
		}
	}
	writer := p
	for writer == p || writer == i {
		writer = (writer + 1) % Nodes
	}
	k := s.A / (Nodes - 1) % Keys
	w.write(writer, Step{Kind: "write", Node: writer, A: k, B: 1 + s.B%5})
	w.event(writer, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(writer)) })
	w.deliverAll()
	w.now += 1_000
	w.ticks()
	w.deliverAll()
	w.connect(i, p)
	w.connect(p, i)
	between := func(f flight) bool { return f.from == i && f.to == p || f.from == p && f.to == i }
	some := func(count int) {
		for range count {
			if at := slices.IndexFunc(w.net, between); at >= 0 {
				w.deliverAt(at)
			}
		}
	}
	some(s.B / 5 % 16)
	w.damage(Step{Kind: "flip", Node: p, A: k, B: s.B / 80 * 2}, p)
	for range 2 {
		w.event(p, func(c *replica.Copy) (replica.Output, error) {
			out, _, err := c.Scrub(w.clock(p), 100)
			return out, err
		})
	}
	some(s.B / 80 % 12)
	rest := w.deliverBut(between)
	w.net = append(w.net, rest...)
	w.deliverAll()
	w.joinAll()
}

// astray damages the place of a row in the tree of a durable node, and then a node that
// does not have the row catches up with that one alone. The writer is a third node, so the
// first one sends the row only when its own comparison finds it, and that push comes late.
func (w *World) astray(s Step) {
	i := s.Node
	p := s.A % w.durable
	if p == i {
		p = (p + 1) % w.durable
	}
	if w.nodes[i].store == nil || w.nodes[p].store == nil || w.nodes[i].full || w.nodes[p].full {
		return
	}
	how := s.B / 64 % 5
	w.Stats["rows astray before a comparison"]++
	for j := range w.nodes {
		if j != i && (how == 0 || j != p) {
			w.disconnect(i, j)
			w.disconnect(j, i)
		}
	}
	writer := p
	for writer == p || writer == i {
		writer = (writer + 1) % Nodes
	}
	k := s.A / Nodes % Keys
	w.wait(writer, Step{Kind: "wait", Node: writer, A: 3 * k, B: 6 * (1 + s.B%4)}) // one edit, and it asks at once
	w.deliverAll()
	w.now += 1_000
	w.ticks()
	w.deliverAll()
	move := Step{Kind: "misplace", Node: p, A: k, B: s.B / 4}
	switch how {
	case 0:
		w.damage(move, p)
		w.catchUp(i) // the comparison of the new link answers it
		w.connect(i, p)
		w.connect(p, i)
	case 1: // the peer can have only the branches in its memory
		w.damage(move, p)
		if s.B/320%2 == 0 {
			w.rest(p)
		}
		w.catchUp(i)
	case 2: // the row moves after the answer with its leaf
		w.catchUp(i)
		w.deliverFirst(untilTheLeaves)
		w.damage(move, p)
		w.rest(p)
	case 3: // no list has a row with an impossible time
		w.damage(Step{Kind: "garble", Node: p, A: k, B: 62 * int(flippedParts-At)}, p)
		w.catchUp(i)
	case 4: // the node that has the row asks
		w.event(p, func(c *replica.Copy) (replica.Output, error) { return c.Compare(w.clock(p), nodeName(i)) })
		w.deliverFirst(untilTheLeaves)
		w.damage(move, p)
		w.rest(p)
	}
	late := w.deliverBut(func(f flight) bool { return f.from == p && f.to == i && f.push })
	w.net = append(w.net, late...)
	w.deliverAll()
	w.joinAll()
}

// untilTheLeaves is the number of the messages in a comparison up to the first leaves:
// AskRoot, TellRoot, AskLeaves, and TellLeaves.
const untilTheLeaves = 4

func (w *World) deliverFirst(count int) {
	for range count {
		if len(w.net) > 0 && w.Failure == "" {
			w.deliverAt(0)
		}
	}
}

func (w *World) rest(i int) {
	if n := w.nodes[i]; n.store != nil {
		w.Stats["copies that rest"]++
		n.copy.Rest()
	}
}
