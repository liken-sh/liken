package simulate

import (
	"cmp"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// catchUp is a program that asked for every edit that is durable. It is the
// question of catchup.go of the agent, with a fresh list of the objects.
type catchUp struct {
	step int
	// durable has the edits that the oracle requires at the end.
	durable []int
	done    [Nodes]bool // the peers that a comparison since then reached
	counted [Nodes]bool // and that were whole
}

// catchUp asks on a node, which then compares with every durable copy.
func (w *World) catchUp(i int) {
	n := w.nodes[i]
	if n.store == nil {
		return
	}
	w.look(i)
	w.pass()
	asked := &catchUp{step: w.moment}
	for _, id := range w.oracle.acked {
		if !slices.Contains(asked.durable, id) {
			asked.durable = append(asked.durable, id)
		}
	}
	n.catching = append(n.catching, asked)
	for j := range w.nodes {
		if j != i && w.counts(j) {
			w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Compare(w.clock(i), nodeName(j)) })
		}
	}
}

// whole reports whether a node never lost anything that its disk had.
func (w *World) whole(i int) bool { return w.nodes[i].replaced == 0 && !w.nodes[i].lies }

// saysWhole reads the mark that the copy keeps in its own file.
func (w *World) saysWhole(i int) (whole bool) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		st, err := tx.State()
		whole = st.Whole
		return err
	}))
	return whole
}

// doubts notes that a copy lost something, so the comparisons before do not count, also
// when the copy was not whole already.
func (w *World) doubts(i int, wasWhole, told bool) {
	n := w.nodes[i]
	if wasWhole && !told && !w.saysWhole(i) {
		w.violate("quiet-loss", "node %d is not whole any more, and the event does not say so", i)
	}
	if told || n.wasWhole && !w.saysWhole(i) {
		n.healed, n.doubted = [Nodes]bool{}, w.moment
		n.losses = append(n.losses, w.moment)
		for _, asked := range n.catching {
			asked.done, asked.counted = [Nodes]bool{}, [Nodes]bool{}
		}
	}
	n.wasWhole = w.saysWhole(i)
}

// heal marks a copy as whole again after a comparison with every other durable
// copy. The map has the step in which each complete comparison began.
func (w *World) heal(i int, compared map[int]int) {
	n := w.nodes[i]
	if n.store == nil || w.Failure != "" || len(compared) == 0 || w.saysWhole(i) {
		return
	}
	for peer, begin := range compared {
		n.healed[peer] = n.healed[peer] || begin > n.doubted
	}
	for j := range w.nodes {
		if j != i && w.counts(j) && !n.healed[j] {
			return
		}
	}
	w.Stats["copies whole again"]++
	w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.SetWhole(w.clock(i)) })
}

// caughtUp counts a comparison for the questions of a node. An edit is durable
// when copies of the D durable ones have it, so D - copies + 1 of them always
// have one in common with those.
func (w *World) caughtUp(i int, r replica.Compared) {
	n := w.nodes[i]
	peer := nodeNumber(r.Peer)
	n.catching = slices.DeleteFunc(n.catching, func(asked *catchUp) bool {
		if begin, ok := n.claims[claimKey{peer, r.Begun}]; r.Complete && ok && begin.step >= asked.step && begin.step > n.doubted {
			asked.done[peer] = true
			asked.counted[peer] = r.Whole
		}
		durable, counted, compared, missing := 0, 0, 0, 0
		for j := range w.nodes {
			switch {
			case !w.counts(j):
			case j == i:
				durable++
				if w.whole(j) && w.saysWhole(j) {
					counted++
				}
			case !asked.done[j]:
				durable++
				missing++
			default:
				durable++
				compared++
				if w.whole(j) && asked.counted[j] {
					counted++
				}
			}
		}
		if compared == 0 || missing > 0 && counted < max(1, durable-w.copies+1) {
			return false
		}
		w.Stats["programs that caught up"]++
		w.checkCaughtUp(i, asked)
		return true
	})
}

// showsLater reports whether the row on a node is an edit that wins against another. When
// nobody recorded that loss, untold-loss stops the history at the node that replaced the
// other one.
func (w *World) showsLater(i int, e *edit) bool {
	id := w.nodes[i].view.rows[e.key]
	row := w.oracle.edits[id].stamp
	return id != 0 && !w.nodes[i].view.damaged[e.key] && !row.Doubtful() &&
		cmp.Or(cmp.Compare(row.At, e.stamp.At), cmp.Compare(row.Site, e.stamp.Site), cmp.Compare(row.N, e.stamp.N)) > 0
}

// spoiledAmong reports whether the record of an edit was damaged on the node that
// asked, or on one that it compared with.
func (w *World) spoiledAmong(asked *catchUp, i, id int) bool {
	for j := range w.nodes {
		if (j == i || asked.done[j]) && w.spoiled(j, id) {
			return true
		}
	}
	return false
}

// lostAmong reports whether the disk of a peer that was asked lost an edit, and the
// peer did not know that when it was asked. It then says that it is whole.
func (w *World) lostAmong(asked *catchUp, id int) bool {
	for j := range w.nodes {
		if asked.done[j] && w.lostSince(j, asked.step, id).holds {
			return true
		}
	}
	return false
}

// checkCaughtUp checks the chain: an edit that one node called durable is on a
// node that caught up afterwards.
func (w *World) checkCaughtUp(i int, asked *catchUp) {
	for _, id := range asked.durable {
		e := &w.oracle.edits[id]
		if e.claimed&(1<<i) == 0 && !w.allowed("stale-catch-up", w.expired(id), w.claimed(id), w.lostSince(i, asked.step, id), reason{"a peer that it asked lost the row", w.lostAmong(asked, id) && w.durableWith(id, i) > 0}, reason{"its record was damaged", w.spoiledAmong(asked, i, id) && w.durableWith(id, i) > 0},
			reason{"it lost to the edit in the row", w.showsLater(i, e)}) {
			w.violate("stale-catch-up", "node %d has every durable edit, it says, and does not have edit %d on key %d", i, id, e.key)
		}
	}
}
