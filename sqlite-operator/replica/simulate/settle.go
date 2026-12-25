package simulate

import (
	"fmt"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// finish ends the faults and checks that the copies agree within a fixed
// number of comparisons.
func (w *World) finish() {
	clear(w.cut)
	w.calm()
	for i, n := range w.nodes {
		w.register(i, true)
		n.schema = len(Schemas) - 1
		w.must(n.disk.Migrate(n.schema))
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
	w.deliverAll()
	for i, n := range w.nodes {
		if n.gone {
			// Nothing says that a row is gone with its version until the next start.
			n.gone = false
			for k := range Keys {
				n.find(k, w.moment)
			}
			w.reload(i)
			w.boot(i)
		}
	}
	w.deliverAll()
	why := ""
	for round := range settleRounds {
		w.log("--- round %d", round)
		w.round()
		if why = w.unsettled(); why == "" || w.Failure != "" {
			break
		}
	}
	if why != "" {
		w.violate("unsettled", "after %d rounds with no fault: %s", settleRounds, why)
	}
	w.askAgain()
	for _, id := range w.oracle.acked {
		e := &w.oracle.edits[id]
		if e.claimed == 0 && e.forked {
			w.Stats["durable edits lost to an unnoticed old image"]++
		}
		if e.claimed == 0 && !w.allowed("silent-loss", w.expired(id), w.claimed(id)) {
			w.violate("silent-loss", "edit %d on key %d was reported durable, and no node has it, an edit on top of it, or its record", id, e.key)
		}
	}
	if w.Failure == "" {
		w.checkQuiet()
	}
	if w.Failure == "" {
		w.checkExpiry()
	}
}

// calm takes back the faults that wait for the next event of a node.
func (w *World) calm() {
	for _, n := range w.nodes {
		n.locked, n.dies = 0, ""
	}
}

// askAgain lets every program that had an answer ask a second time. An edit can
// lose after the first answer, or the node had not heard of it yet. Now every
// record is everywhere, so the second answer has to say it.
func (w *World) askAgain() {
	for i, n := range w.nodes {
		n.asks = append(n.asks, n.told...)
		n.told = nil
		for len(n.asks) > 0 && w.Failure == "" {
			w.Stats["programs that asked again"]++
			w.ask(i)
		}
	}
	w.deliverAll()
	for i, n := range w.nodes {
		if len(n.asked) > 0 {
			w.violate("unsettled", "node %d did not answer %d programs that asked again", i, len(n.asked))
		}
	}
}

// checkQuiet lets a program write, and checks that every copy can be removed
// again after a moment, with no comparison that somebody asked for.
func (w *World) checkQuiet() {
	const writer = Nodes - 1
	for b := 1; b < 5 && w.write(writer, Step{Kind: "write", Node: writer, B: b}) == 0; b++ {
	}
	w.event(writer, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(writer)) })
	w.deliverAll()
	for range 3 {
		w.now += 2_000
		w.ticks()
		w.deliverAll()
	}
	if why := w.unsettled(); why != "" {
		w.violate("not-quiet", "a moment after a program of node %d wrote: %s", writer, why)
	}
}

const settleRounds = 5

// round lets every deadline pass, checks every row, and compares every pair.
func (w *World) round() {
	for range 2 {
		w.now += 40_000
		w.ticks()
		w.deliverAll()
	}
	for i := range w.nodes {
		w.event(i, func(c *replica.Copy) (replica.Output, error) {
			out, _, err := c.Scrub(w.clock(i), 1000)
			return out, err
		})
		w.deliverAll()
	}
	w.compareAll()
}

func (w *World) compareAll() {
	for i := range w.nodes {
		for j := range w.nodes {
			if i != j {
				w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Compare(w.clock(i), nodeName(j)) })
			}
		}
	}
	w.deliverAll()
}

// unsettled says what is still wrong when the copies should agree.
func (w *World) unsettled() string {
	var first map[replica.Sum]bool
	for i, n := range w.nodes {
		if n.view.rows != w.nodes[0].view.rows {
			return fmt.Sprintf("nodes 0 and %d have the edits %v and %v", i, w.nodes[0].view.rows, n.view.rows)
		}
		lost := map[replica.Sum]bool{}
		bad := ""
		w.must(n.raw.View(func(tx replica.Tx) error {
			if _, _, err := tx.Strays(replica.Key{}, 1000, func(r replica.Row) bool {
				bad = fmt.Sprintf("key %d of node %d has no version", keyNumber(r.Key), i)
				return true
			}); err != nil {
				return err
			}
			days, err := tx.LostDays()
			for _, d := range days {
				tx.Lost(d, func(l replica.LostRecord) bool {
					lost[l.Row.Sum()] = true
					return true
				})
			}
			tx.Changes(0, func(ch replica.Change) bool {
				if ch.Sealed && (ch.Sum != ch.Row.Sum() || ch.Leaf != ch.Key.Leaf()) {
					bad = fmt.Sprintf("key %d of node %d is damaged", keyNumber(ch.Key), i)
				}
				if k := keyNumber(ch.Key); w.oracle.byRow[identity(ch.Row)] != n.view.rows[k] {
					bad = fmt.Sprintf("key %d of node %d has contents that nobody wrote", k, i)
				}
				return true
			})
			return err
		}))
		if first == nil {
			first = lost
		}
		for sum := range first {
			if !lost[sum] || len(lost) != len(first) {
				bad = fmt.Sprintf("nodes 0 and %d have %d and %d lost records", i, len(first), len(lost))
			}
		}
		if len(first) == 0 && len(lost) > 0 {
			bad = fmt.Sprintf("node 0 has no lost record and node %d has %d", i, len(lost))
		}
		if bad != "" {
			return bad
		}
		if len(n.asked) > 0 {
			return fmt.Sprintf("node %d did not answer %d waits", i, len(n.asked))
		}
		unsent, err := n.copy.Unsent()
		w.must(err)
		if unsent.Count > 0 {
			return fmt.Sprintf("node %d has %d unsent edits", i, unsent.Count)
		}
		safe, err := n.copy.SafeToRemove(false)
		w.must(err)
		if !safe && !(i < w.durable && w.durable-1 < w.copies) { // too few others are durable
			return fmt.Sprintf("node %d does not say that it can be removed", i)
		}
		if safe {
			w.checkSafe(i)
			w.checkEvict(i)
			if evict, err := n.copy.SafeToEvict(); err != nil || !evict {
				return fmt.Sprintf("node %d can be removed, and does not say that it can be away: %v", i, err)
			}
		}
		w.checkTree(i)
		w.follow(i)
	}
	return ""
}

// checkSealed checks that a node keeps the checksum of each row that it sends, in the
// store or on the list of the agent. A program can have written the row again since.
func (w *World) checkSealed(i int, rows []replica.Row) {
	n := w.nodes[i]
	w.must(n.raw.View(func(tx replica.Tx) error {
		for _, r := range rows {
			if id := w.oracle.byRow[identity(r)]; id != 0 {
				w.oracle.edits[id].left |= 1 << i
			}
			ch, ok, err := tx.Row(r.Key)
			if err != nil {
				return err
			}
			if !ok || ch.Version.Stamp != r.Version.Stamp {
				continue
			}
			if ch.Sealed && ch.Sum == r.Sum() || slices.ContainsFunc(n.unsealed, func(u replica.Unsealed) bool { return u.Seq == ch.Seq && u.Sum == r.Sum() }) {
				if id := w.oracle.byRow[identity(r)]; id != 0 {
					w.oracle.edits[id].checked |= 1 << i
					if w.oracle.edits[id].unchecked.node == i {
						w.oracle.edits[id].unchecked = uncheckedBy{}
					}
				}
				continue
			}
			w.violate("unsealed", "node %d sends key %d, and its checksum is on no disk", i, keyNumber(r.Key))
		}
		return nil
	}))
}

// checkTree compares the fingerprints in memory with ones made from nothing.
// While a row waits for its seal, a bit that flipped in its old checksum can
// still be in the one and not in the other.
func (w *World) checkTree(i int) {
	n := w.nodes[i]
	sealed := true
	w.must(n.raw.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(ch replica.Change) bool {
			sealed = sealed && ch.Sealed
			return true
		})
	}))
	w.Stats["fingerprints checked"]++
	built, err := replica.Open(n.raw, 1, replica.Config{})
	w.must(err)
	if n.copy.Root() == built.Root() {
		n.adrift = false
		return
	}
	if !w.allowed("stale-tree",
		reason{"a row is damaged", slices.Contains(n.view.damaged[:], true)},
		reason{"the disk lost a row", n.adrift || n.lost != [Keys]int{}},
		reason{"a row waits for its seal", !sealed}) {
		w.violate("stale-tree", "the fingerprints of node %d are not those of its rows", i)
	}
}

// checkExpiry lets 32 days pass and checks that no lost record comes back.
func (w *World) checkExpiry() {
	w.now += 32 * day
	// Only one node notices the date at first, and the others still have the
	// records when they compare with it.
	w.event(0, func(c *replica.Copy) (replica.Output, error) { return c.Tick(w.clock(0)) })
	w.deliverAll()
	w.compareAll()
	w.checkNoneLost(0)
	w.ticks()
	w.deliverAll()
	w.compareAll()
	for i := range w.nodes {
		w.checkNoneLost(i)
	}
}

func (w *World) checkNoneLost(i int) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		days, err := tx.LostDays()
		if len(days) > 0 {
			w.violate("kept-forever", "node %d has the lost records of day %d on day %d", i, days[0], w.today())
		}
		return err
	}))
}
