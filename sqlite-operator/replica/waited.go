package replica

import (
	"maps"
	"slices"
)

// A row that a program waits for does not have to stand behind the rows of an
// import. The copy sends it again in an extra push, outside of the stream and its window.
// The receipt proves the wait at that peer and nothing else: the counters that a
// safe removal reads stay where the stream has them.
//
// An edit counts by the key that it had when the program asked, and never by
// its number alone. A run of a version names numbers of its own row only, and the ones
// in between can be edits of other rows.

// extra is a push of the rows of some waits.
type extra struct {
	id     uint64
	sent   int64
	proofs []proof
	rows   []named
}

// proof is where the rows of a wait are in an extra push.
type proof struct {
	wait *wait
	rows []int
}

// sendWaited sends a durable peer the rows of each open wait that has no proof there
// and that the stream does not prove soon. It runs after every event, so it does not
// matter how an earlier push got lost. Only one extra push is under way to each
// peer. The waits that begin meanwhile share the next one, so their number costs
// the peer no syncs.
func (c *Copy) sendWaited(p *peer) error {
	if !p.connected || !p.durable || p.extra != nil || !slices.ContainsFunc(c.waits, p.needsExtra) {
		return nil
	}
	x, push, ch := &extra{}, Push{Waited: true}, chunk{}
	places := map[string]int{} // of the rows in the push, by the encoded key
	if err := c.store.View(func(tx Tx) error {
		for _, w := range c.waits {
			if !p.needsExtra(w) {
				continue
			}
			rows, full, err := c.addWaited(tx, p, w, places, &push, &ch)
			switch {
			case err != nil:
				return err
			case rows != nil:
				x.proofs = append(x.proofs, proof{w, rows})
			case full && len(x.proofs) > 0:
				return nil // it goes with the next push
			default:
				w.exact = false
			}
		}
		return nil
	}); err != nil || len(x.proofs) == 0 {
		return err
	}
	if !p.waiting() {
		p.progress = c.now
	}
	x.id, x.sent, x.rows = c.id(), c.now, ch.rows
	push.Chunk = x.id
	p.extra = x
	c.send(p, push)
	return nil
}

// addWaited adds all rows of a wait to a push, or none. Without them it reports whether
// the push has no place for them. Otherwise one of them proves nothing: it is gone or
// damaged, or another edit took its place that never saw it.
func (c *Copy) addWaited(tx Tx, p *peer, w *wait, places map[string]int, push *Push, ch *chunk) (rows []int, full bool, err error) {
	before, bytes := len(push.Rows), ch.bytes
	undo := func() {
		push.Rows, ch.rows, ch.bytes, ch.omitted = push.Rows[:before], ch.rows[:before], bytes, false
		maps.DeleteFunc(places, func(_ string, place int) bool { return place >= before })
	}
	for _, n := range slices.Sorted(maps.Keys(w.rows)) {
		id := string(w.rows[n].Append(nil))
		place, there := places[id]
		if !there {
			row, ok, err := tx.Row(w.rows[n])
			if err != nil {
				return nil, false, err
			}
			full := ok && (len(push.Rows) == maxItems || !c.add(push, ch, p, row))
			if !ok || full || ch.omitted {
				undo()
				return nil, full, nil
			}
			place = len(push.Rows) - 1
			places[id] = place
		}
		if !push.Rows[place].Version.Saw(Stamp{Site: w.site, N: n}) {
			undo()
			return nil, false, nil
		}
		rows = append(rows, place)
	}
	return rows, false, nil
}

// needsExtra reports whether a wait has no proof at a peer, and no receipt under way
// can give it.
func (p *peer) needsExtra(w *wait) bool {
	if !p.canProve(w) || p.proves(w) {
		return false
	}
	// A chunk gives credit only after each one before it.
	return slices.ContainsFunc(p.chunks, func(ch chunk) bool { return ch.lost }) || !slices.ContainsFunc(p.chunks, func(ch chunk) bool {
		return ch.last && ch.stream == p.stream && p.based == p.stream && ch.upto >= w.through
	})
}

// canProve reports whether an extra push can prove a wait at a peer. One that refused a
// row can get its table later, and then the stream or the next link has the proof.
func (p *peer) canProve(w *wait) bool {
	return w.exact && p.connected && w.refused[p] != p.token
}

// extraReceipt takes the receipt of an extra push. The rows of one wait say nothing about
// another one.
func (c *Copy) extraReceipt(p *peer, m Receipt) {
	x := p.extra
	if x == nil || x.id != m.Chunk || len(m.Results) != len(x.rows) || m.Through != 0 {
		return
	}
	p.extra, p.progress = nil, c.now
	p.lostBefore(x.id)
	for i, r := range m.Results {
		if r == Lost {
			c.lostAtPeer(x.rows[i].gone...)
		}
	}
	for _, pr := range x.proofs {
		if slices.ContainsFunc(pr.rows, func(place int) bool { return m.Results[place] == Refused }) {
			pr.wait.refused[p] = p.token
		} else {
			pr.wait.proved[p] = true
		}
	}
}
