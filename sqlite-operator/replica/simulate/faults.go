package simulate

import (
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// first is the message that has to arrive before the one at x, or x itself. A link
// has two lanes, and each keeps its order. A message of an earlier link never
// comes after one of a later link.
func (w *World) first(x int) int {
	if w.loose {
		return x
	}
	f := w.net[x]
	return slices.IndexFunc(w.net, func(o flight) bool {
		return o.from == f.from && o.to == f.to && (o.bulk == f.bulk || o.link != f.link)
	})
}

// network has the steps for messages and links.
func (w *World) network(s Step, i, other int) {
	take := func(x int) flight {
		f := w.net[x]
		w.net = slices.Delete(w.net, x, x+1)
		return f
	}
	switch s.Kind {
	case "deliver":
		for range 1 + s.A%8 {
			if len(w.net) == 0 {
				return
			}
			x := 0
			if s.B%2 == 1 {
				x = s.B % len(w.net)
			}
			w.deliver(take(w.first(x)))
		}
	case "drop":
		if len(w.net) > 0 {
			take(s.A % len(w.net))
			w.Stats["messages lost"]++
		}
	case "repeat":
		if len(w.net) > 0 {
			x := s.A % len(w.net)
			if w.loose {
				w.net = append(w.net, w.net[x])
			} else {
				w.net = slices.Insert(w.net, x, w.net[x])
			}
			w.Stats["messages repeated"]++
		}
	case "overflow":
		if len(w.net) > 0 {
			f := take(s.A % len(w.net))
			w.Stats["peers overflowed"]++
			w.event(f.from, func(c *replica.Copy) (replica.Output, error) {
				return c.Overflowed(w.clock(f.from), nodeName(f.to))
			})
		}
	case "cut":
		w.cut[[2]int{i, other}] = true
		if s.B%2 == 0 {
			w.cut[[2]int{other, i}] = true
		}
	case "heal":
		clear(w.cut)
	case "disconnect":
		w.disconnect(i, other)
	case "connect":
		w.connect(i, other)
	}
}

// damage has the faults of a node and its disk.
func (w *World) damage(s Step, i int) {
	n := w.nodes[i]
	w.pass()
	switch s.Kind {
	case "kill":
		w.Stats["kills"]++
		w.must(n.disk.Kill())
		w.boot(i)
	case "power":
		if n.lies {
			n.replaced = w.moment
		}
		w.Stats["power cuts"]++
		w.overtaken(i, "a power cut")
		w.must(n.disk.PowerCut(s.A % 4))
		n.newSite = true // the boot ID is another one
		n.sent = 0       // /run is empty after a boot
		n.boot++
		if n.lies {
			w.uncheck(i, lieUnchecked)
		}
		w.replaceDisk(i)
	case "wipe":
		if w.mayDamage(i) {
			w.Stats["disks wiped"]++
			w.overtaken(i, "a wiped disk")
			w.fresh(i)
			w.boot(i)
		}
	case "image":
		image, err := n.disk.Image()
		w.must(err)
		n.image, n.imageBoot = image, n.recorded
	case "restore", "rewind", "unnoticed":
		w.restore(i, s.Kind)
	case "lie":
		if w.mayDamage(i) {
			w.Stats["disks that lie"]++
			n.lies = true
			n.disk.Lie()
		}
	case "flip", "garble", "misplace", "disagree":
		if k := s.A % Keys; n.view.rows[k] != 0 && w.mayDamage(i) {
			w.look(i)
			what, bit, name := Flipped(s.B%2), s.B/2, "bits flipped"
			if s.Kind == "garble" {
				parts := int(flippedParts - At)
				what, bit, name = At+Flipped(s.B%parts), s.B/parts, "bits flipped in a version"
			}
			if s.Kind == "misplace" {
				what, bit, name = Leaf, s.B, "bits flipped in a leaf"
			}
			if s.Kind == "disagree" {
				// A damaged index is no reason to doubt a row, so it has its own count.
				what, bit, name = EntrySum+Flipped(s.B%4), s.B/4, "entries of the index damaged"
				if what == TableSum || what == TableLeaf {
					name = "bits flipped in a table and not in its index"
				}
			}
			sealed := w.sealed(i, k)
			if !sealed && w.oracle.edits[n.view.rows[k]].left&(1<<i) == 0 {
				return // the row never left, so nobody can know
			}
			flipped, err := n.disk.Flip(keyOf(k), what, bit)
			w.must(err)
			if flipped && !sealed {
				w.Stats["bits flipped before the seal"]++
			}
			if flipped {
				w.Stats[name]++
				n.unsummed = n.unsummed || what == Checksum || what == TableSum
				if s.Kind == "misplace" || s.Kind == "disagree" && what != TableSum {
					return // the row itself is whole, so nothing is excused
				}
				n.view.damaged[k], n.flipped[k] = true, w.moment
				if s.Kind == "garble" {
					n.garbled[k], w.oracle.garbled[k] = true, true
				}
				e := &w.oracle.edits[n.view.rows[k]]
				e.flipped |= 1 << i
				if s.Kind == "garble" {
					e.garbledAt |= 1 << i
				}
				e.garbled = e.garbled || e.node == i
				if !sealed {
					w.flippedUnchecked(i, k)
				}
			}
		}
	case "mislay":
		if len(n.unsealed) > 0 && !n.listLost && w.mayDamage(i) {
			w.Stats["lists of checksums lost"]++
			n.listLost = true // a running agent still has it in its memory
		}
	case "spoil":
		if w.mayDamage(i) {
			w.look(i)
			flipped, err := n.disk.FlipLost(s.A, s.B)
			w.must(err)
			if flipped {
				w.Stats["bits flipped in a lost record"]++
				old := n.view.lost
				w.reload(i)
				if n.spoiled == nil {
					n.spoiled = map[int]int{}
				}
				if n.unreadable == nil {
					n.unreadable = map[int]lostEdit{}
				}
				for _, l := range old {
					if !slices.ContainsFunc(n.view.lost, func(o lostEdit) bool { return o.id == l.id }) {
						n.spoiled[l.id], n.unreadable[l.id] = w.moment, l
					}
				}
			}
		}
	case "missite":
		if w.mayDamage(i) {
			w.Stats["bits flipped in a site"]++
			w.must(n.disk.FlipSite(s.B % 63))
		}
	case "stray":
		k := s.A % plays
		w.look(i)
		if n.view.rows[k] != 0 || !w.mayDamage(i) {
			return
		}
		added, err := n.disk.Stray(keyOf(k), []replica.Column{{Name: "position", Value: replica.Value{Type: replica.Integer, Integer: int64(1 + s.B%5)}}})
		w.must(err)
		if added {
			w.Stats["rows without a version"]++
			n.strayed[k] = true
		}
	case "lose", "lose newest":
		w.lose(i, s)
	case "migrate":
		n.schema = min(n.schema+1, len(Schemas)-1)
		w.must(n.disk.Migrate(n.schema))
	case "full":
		n.full = !n.full
		if !n.full && n.store == nil {
			w.boot(i)
		}
	}
}

// early damages a row in the time between its first message and its checksum. The
// agent does not get the write lock when B is odd, and starts again when B/2 is even.
// The list with the checksum can be lost then, or the row leaves once more, to a node
// that did not take more messages before.
func (w *World) early(i int, s Step) {
	n := w.nodes[i]
	if n.store == nil || n.full {
		return
	}
	next := ""
	if s.B%2 == 1 {
		next = map[int]string{0: "again", 1: "again", 2: "again", 3: "mislay", 4: "restore"}[s.A/Keys%32]
	}
	slow := (i + 1 + s.B/4%(Nodes-1)) % Nodes
	wake := func(a, b int) (held []flight) {
		w.write(i, Step{Kind: "write", Node: i, A: a, B: b})
		w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(i)) })
		return w.deliverBut(func(f flight) bool { return next == "again" && f.from == i && f.to == slow })
	}
	n.locked = s.B % 2
	var held []flight
	if next == "again" {
		n.locked = 1000
		for b := range manyMessages {
			held = append(held, wake(s.A+1, 1+b%4)...)
		}
	}
	held = append(held, wake(s.A, s.B/4)...)
	if next != "again" {
		n.locked = 0
	}
	w.damage(Step{Kind: "flip", Node: i, A: s.A, B: s.B / 4 * 2}, i)
	switch next {
	case "again":
		w.net = append(held, w.net...)
		w.deliverAll()
		n.locked = 0
	case "mislay":
		w.damage(Step{Kind: "mislay", Node: i}, i)
	case "restore":
		w.damage(Step{Kind: "image", Node: i}, i)
		w.damage(Step{Kind: "restore", Node: i}, i)
	}
	if s.B/2%2 == 0 {
		w.damage(Step{Kind: "power", Node: i}, i)
	}
}

// manyMessages is as many pushes as a peer can leave without a receipt.
const manyMessages = 16

func (w *World) sealed(i, k int) (sealed bool) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		ch, _, err := tx.Row(keyOf(k))
		sealed = ch.Sealed
		return err
	}))
	return sealed
}

// misplaced reports whether a row has a wrong number of its leaf. The agent can
// count the row there since its start.
func (w *World) misplaced(i, k int) (misplaced bool) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		ch, ok, err := tx.Row(keyOf(k))
		misplaced = ok && ch.Sealed && ch.Leaf != ch.Key.Leaf()
		return err
	}))
	return misplaced
}

// lose takes the row, its version, or both from a disk.
func (w *World) lose(i int, s Step) {
	n, k := w.nodes[i], s.A%Keys
	if s.Kind == "lose newest" && n.newest != 0 {
		k = w.oracle.edits[n.newest].key // perhaps no other node has it yet
	}
	disk, ok := n.disk.(Loser)
	if !ok || n.view.rows[k] == 0 || !w.mayDamage(i) {
		return
	}
	w.look(i)
	what := Lost(s.B % int(lostParts))
	misplaced := w.misplaced(i, k)
	lost, err := disk.Lose(keyOf(k), what)
	w.must(err)
	if !lost {
		return
	}
	w.Stats[[]string{"rows lost", "versions lost", "rows and versions lost"}[what]]++
	n.view.damaged[k], n.flipped[k] = true, w.moment
	n.strayed[k] = what == LostVersion
	if what != LostRow {
		if n.everLost == nil {
			n.everLost = map[int]bool{}
		}
		n.everLost[n.view.rows[k]] = true
		n.adrift = n.adrift || misplaced
		n.lost[k], n.gone = n.view.rows[k], n.gone || what == LostBoth
	}
	e := &w.oracle.edits[n.view.rows[k]]
	e.flipped |= 1 << i
	e.garbled = e.garbled || e.node == i
}

// replaceDisk starts a node again after its disk lost commits.
func (w *World) replaceDisk(i int) {
	n := w.nodes[i]
	raw, err := n.disk.Open(n.site)
	w.must(err)
	n.raw = raw
	w.reload(i)
	w.boot(i)
}

// restore puts an old image back. A new file has another inode, which the
// agent sees. An image that was copied over the file ("rewind") has the same
// one, and the agent finds that the counter is lower than the one in /run.
// When it runs past that number first ("unnoticed"), nobody can find it, and
// the edits by this site are outside the promise.
func (w *World) restore(i int, kind string) {
	n := w.nodes[i]
	if n.image == nil || !w.mayDamage(i) {
		return
	}
	w.Stats["old images restored"]++
	w.must(n.disk.Restore(n.image))
	n.replaced = w.moment
	raw, err := n.disk.Open(n.site)
	w.must(err)
	var st replica.State
	w.must(raw.View(func(tx replica.Tx) (err error) { st, err = tx.State(); return err }))
	n.site = st.Site
	n.recorded = n.imageBoot
	n.newSite = n.newSite || kind == "restore" || n.imageBoot != n.boot || kind == "rewind" && st.Seq < n.sent
	n.forked = n.forks[st.Site]
	if n.newSite {
		n.unsealed, n.listLost = nil, false // the agent drops the list of the newer file
		w.uncheck(i, olderUnchecked)
	}
	if !n.newSite {
		w.uncheck(i, unseenUnchecked)
		w.Stats["old images restored unnoticed"]++
		if kind == "unnoticed" {
			if n.forks == nil {
				n.forks = map[int64]bool{}
			}
			n.forks[st.Site], n.forked = true, true
		}
		for id := range w.oracle.edits {
			if e := &w.oracle.edits[id]; e.stamp.Site == st.Site && e.stamp.N > st.Seq {
				e.forked = true
			}
		}
	}
	// The programs were stopped first, as the manual says.
	n.asks, n.asked, n.told, n.races, n.answers = nil, nil, nil, nil, nil
	n.mirror, n.followed, n.followedS = [Keys]replica.Sum{}, 0, 0
	w.replaceDisk(i)
}
