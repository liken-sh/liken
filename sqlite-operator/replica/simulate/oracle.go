package simulate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// edit is what the oracle knows about one version: which edit its writer saw
// in the row. It never looks at the history inside a version.
type edit struct {
	key    int
	parent int // the edit that the writer saw, or zero
	node   int
	step   int
	stamp  replica.Stamp
	// forked is an edit by a site whose file went back in time with nobody
	// noticing. The design promises nothing for these numbers.
	forked bool
	// onDamage is an edit on top of a row whose version was damaged. Its time
	// and its history can be wrong, so it can lose to an edit that it saw.
	onDamage bool
	// renewed is an edit that the logic made of a damaged row. It does not
	// claim to have seen the edits before it.
	renewed bool
	// version is what the writer stored. It is here only to find an edit on top
	// of damage that claims an edit which its writer never saw.
	version replica.Version
	excused bool // counted
	// garbled is an edit whose contents were damaged on the disk of its
	// writer.
	garbled bool
	flipped uint8 // every node whose copy was damaged
	// garbledAt is flipped for the damage to a version, whose number can then
	// be the one of another edit.
	garbledAt uint8
	// beaten has the nodes that had a greater version when the edit came.
	beaten uint8
	// retaken has the ones of them that lost that version by damage, and then took the edit.
	retaken uint8
	lost    bool  // a lost record of it was made somewhere
	day     int64 // the earliest day of those records

	// Which nodes have it, a version that descends from it, or its record.
	synced  uint8 // on a disk that keeps it through a power cut, now
	claimed uint8 // the same, but believing a disk that lies
	ever    uint8 // claimed at any time
	left    uint8 // the nodes whose agent sent it in a push

	// checked has the nodes that had its checksum, in the store or on the list of the
	// agent, after it left. unchecked is the fault that took that away on a node, and one
	// disk only can have it.
	checked   uint8
	unchecked uncheckedBy
	// madeBy is the fault without which the copy would have noticed that a bit made
	// these contents out of the edit madeOf. "" is for a real edit.
	madeBy string
	madeOf int
	// damaged has the edits with madeOf here. A node with a later edit on top of this
	// one needs none of them.
	damaged []int
}

// uncheckedBy is how a node lost the checksum of an edit that left.
type uncheckedBy struct {
	node  int
	fault string // "" for none
}

// unread reports whether the edit was damaged and nobody has the true one: each
// node that had it damaged it too, or lost its disk or took back an older one
// since. A durable node that no fault may touch never had it, so the edit was
// not durable. The writers must be told, of this one and of those before it.
func (w *World) unread(e *edit) bool {
	for i, n := range w.nodes {
		if (e.ever&(1<<i) != 0 || i == e.node) && e.flipped&(1<<i) == 0 && n.replaced <= e.step {
			return false
		}
		// A new disk can have it from a node that is gone since.
		if id := n.view.rows[e.key]; w.oracle.edits[id].stamp == e.stamp && !n.view.damaged[e.key] {
			return false
		}
	}
	return e.flipped != 0
}

// untold reports whether an edit is gone because a later one on top of it was
// damaged, so its writer has to be told.
func (w *World) untold(id int) bool {
	for later := id; later < len(w.oracle.edits); later++ {
		if w.oracle.descends(later, id) && w.unread(&w.oracle.edits[later]) {
			return true
		}
	}
	return false
}

// builtOnDamage reports whether a node wrote one of the edits from id up to later
// on top of a version that its disk had damaged. That edit then has a wrong history.
func (o *oracle) builtOnDamage(later, id int) bool {
	for later != id && later != 0 {
		under := o.edits[later].parent
		if o.edits[under].garbledAt&(1<<o.edits[later].node) != 0 {
			return true
		}
		later = under
	}
	return false
}

// descendants has an edit and every edit on top of it.
func (w *World) descendants(id int) (all []int) {
	for later := id; id != 0 && later < len(w.oracle.edits); later++ {
		if w.oracle.descends(later, id) {
			all = append(all, later)
		}
	}
	return all
}

// damagedOn finds the edit whose version a disk damaged. A damaged version still
// has two of the three parts of its stamp, because one bit is wrong.
func (o *oracle) damagedOn(i, k int, s replica.Stamp) int {
	for id := len(o.edits) - 1; id > 0; id-- {
		e := &o.edits[id]
		same := 0
		for _, is := range []bool{e.stamp.At == s.At, e.stamp.Site == s.Site, e.stamp.N == s.N} {
			if is {
				same++
			}
		}
		if e.key == k && e.garbledAt&(1<<i) != 0 && same == 2 {
			return id
		}
	}
	return 0
}

// earlierByDamage reports whether a node wrote the key of an alert on top of a
// version whose time damage had made earlier. An older edit of the node, which had
// lost, is then greater than the row.
func (o *oracle) earlierByDamage(i int, a replica.Alert) bool {
	if a.Peer == "" {
		return false
	}
	return slices.ContainsFunc(o.edits, func(e edit) bool {
		under := &o.edits[e.parent]
		return e.key == keyNumber(a.Key) && e.node == i && under.garbledAt&(1<<i) != 0 && e.stamp.At <= under.stamp.At && replica.Compare(replica.Row{Version: replica.Version{Stamp: a.Stamp}}, replica.Row{Version: replica.Version{Stamp: e.stamp}}) > 0
	})
}

type oracle struct {
	edits   []edit // edits[0] is no edit
	byRow   map[replica.Sum]int
	byStamp map[stampKey]int
	acked   []int
	told    map[int]bool // also of a program that read its rows again
	// garbled has the keys that had a damaged version on some node.
	garbled [Keys]bool
	exempt  [Keys]bool // counted
}

type stampKey struct {
	key int
	replica.Stamp
}

func newOracle() oracle {
	return oracle{edits: make([]edit, 1, 64), byRow: map[replica.Sum]int{}, byStamp: map[stampKey]int{}, told: map[int]bool{}}
}

// add also takes an edit that a node makes again after its file went back: with
// the same clock and the same contents, it is the same row in every byte.
func (o *oracle) add(e edit, sum replica.Sum) int {
	if id, ok := o.byRow[sum]; ok {
		o.edits[id].forked = o.edits[id].forked || e.forked
		return id
	}
	o.edits = append(o.edits, e)
	id := len(o.edits) - 1
	o.byRow[sum] = id
	o.byStamp[stampKey{e.key, e.stamp}] = id
	return id
}

// identity is a checksum of a whole row that does not use the one of the
// logic, so the oracle also notices what that one leaves out.
func identity(r replica.Row) replica.Sum {
	full := sha256.Sum256(r.Append(make([]byte, 0, 256)))
	return replica.Sum(full[:16])
}

// descends reports whether e is from, or was written on top of it. An edit on top of its
// damaged contents counts too, as on a damaged row that nobody read yet.
func (o *oracle) descends(e, from int) bool {
	for child := e; e != 0; e = o.edits[e].parent {
		if e == from || e != child && from != 0 && o.edits[e].madeOf == from && o.edits[e].stamp == o.edits[from].stamp {
			return true
		}
	}
	return false
}

// onDamage reports whether an edit after from, through e, is on top of damage
// or was made of it.
func (o *oracle) onDamage(e, from int) bool {
	for ; e != from && e != 0; e = o.edits[e].parent {
		if o.edits[e].onDamage || o.edits[e].renewed {
			return true
		}
	}
	return false
}

// exempt reports whether a key had a damaged version, and counts the keys.
func (w *World) exempt(k int) bool {
	o := &w.oracle
	if !o.garbled[k] {
		return false
	}
	if !o.exempt[k] {
		o.exempt[k] = true
		w.Stats["excused keys"]++
	}
	return true
}

// excuse reports whether damage took an edit away in a way that nobody can
// notice. Either the edit itself was written on top of a damaged version. Or a
// later one was, and the damaged history that it took over claims this edit,
// which its writer never saw.
func (w *World) excuse(id int) bool {
	o := &w.oracle
	e := &o.edits[id]
	if !o.garbled[e.key] {
		return false
	}
	excused := e.onDamage || o.claimedByDamage(id)
	if excused && !e.excused {
		e.excused = true
		w.Stats["excused edits"]++
	}
	return excused
}

// claimedByDamage reports whether an edit on a damaged version has a history with
// this edit, which its writer never saw.
func (o *oracle) claimedByDamage(id int) bool {
	e := &o.edits[id]
	for later := 1; later < len(o.edits); later++ {
		l := &o.edits[later]
		if l.key == e.key && o.onDamage(later, 0) && l.version.Saw(e.stamp) && !o.descends(later, id) {
			return true
		}
	}
	return false
}

// mark notes that a node has an edit and everything that it was built on.
func (o *oracle) mark(id, node int, honest bool) {
	bit := uint8(1) << node
	set := func(e *edit) {
		e.claimed |= bit
		e.ever |= bit
		if honest {
			e.synced |= bit
		}
	}
	for ; id != 0; id = o.edits[id].parent {
		e := &o.edits[id]
		if e.claimed&bit != 0 && (!honest || e.synced&bit != 0) {
			return
		}
		set(e)
		for _, damaged := range o.edits[e.parent].damaged {
			set(&o.edits[damaged])
		}
		if of := o.edits[e.parent].madeOf; of != 0 && o.edits[of].stamp == o.edits[e.parent].stamp {
			set(&o.edits[of]) // see descends
		}
	}
}

// unmark forgets what a node had, because its disk is gone or went back.
func (o *oracle) unmark(node int) {
	for i := range o.edits {
		o.edits[i].synced &^= 1 << node
		o.edits[i].claimed &^= 1 << node
		o.edits[i].beaten &^= 1 << node
		o.edits[i].retaken &^= 1 << node
	}
}

// view is what the oracle last saw in the table of a node.
type view struct {
	seq     int64
	rows    [Keys]int
	damaged [Keys]bool
	lost    []lostEdit // the records made here, some maybe expired
	dirty   []int      // edits that the next sync puts on the disk
}

type lostEdit struct {
	id  int
	day int64
}

// addLost keeps the earliest day, as a store does.
func (v *view) addLost(id int, l replica.LostRecord) {
	for i := range v.lost {
		if v.lost[i].id == id {
			v.lost[i].day = min(v.lost[i].day, l.Day)
			return
		}
	}
	v.lost = append(v.lost, lostEdit{id, l.Day})
}

// hasLost reports whether the node has a record that an edit lost. Another node can
// have one that did not arrive yet.
func (v *view) hasLost(id int) bool {
	return slices.ContainsFunc(v.lost, func(l lostEdit) bool { return l.id == id })
}

// look reads what changed in the table of a node, and checks each change.
func (w *World) look(i int) {
	n := w.nodes[i]
	if n.store == nil {
		return
	}
	err := n.raw.View(func(tx replica.Tx) error {
		return tx.Changes(n.view.seq, func(ch replica.Change) bool {
			w.saw(i, tx, ch)
			n.view.seq = ch.Seq
			return true
		})
	})
	w.must(err)
}

func (w *World) saw(i int, tx replica.Tx, ch replica.Change) {
	n, o := w.nodes[i], &w.oracle
	k := keyNumber(ch.Key)
	was, damaged := n.view.rows[k], n.view.damaged[k]
	id, ok := o.byRow[identity(ch.Row)]
	if !ok {
		st, err := tx.State()
		w.must(err)
		if w.invented(i, k, ch.Version, st.Site) {
			w.violate("invented", "node %d has a version of key %d that nobody wrote: %+v", i, k, ch.Version)
			return
		}
		// The logic made a new edit of damaged contents. It must not claim to
		// have seen the version whose contents it does not know.
		id = o.add(edit{key: k, node: i, step: w.moment, stamp: ch.Version.Stamp, forked: n.forked, renewed: ch.Version.Doubtful(), version: ch.Version}, identity(ch.Row))
		w.Stats["rows renewed"]++
	}
	if by := o.edits[id].madeBy; by != "" && i != o.edits[id].node &&
		!w.allowed("invented", reason{lieUnchecked, by == lieUnchecked}, reason{listUnchecked, by == listUnchecked}, reason{olderUnchecked, by == olderUnchecked}, reason{unseenUnchecked, by == unseenUnchecked}) {
		w.violate("invented", "node %d has a version of key %d that nobody wrote: %+v", i, k, ch.Version)
		return
	}
	n.garbled[k], n.strayed[k] = false, false
	n.find(k, w.moment)
	if id == was {
		n.view.damaged[k] = false
		return
	}
	if was == 0 || damaged {
		o.edits[id].retaken |= o.edits[id].beaten & (1 << i)
	} else {
		// Its record came first, and the greater version did not come yet.
		o.edits[id].beaten &^= 1 << i
	}
	n.view.rows[k], n.view.damaged[k] = id, false
	n.view.dirty = append(n.view.dirty, id)
	if o.edits[id].node != i {
		w.Stats["rows merged"]++
	}
	if was == 0 {
		return
	}
	if o.edits[id].renewed && !o.edits[was].renewed && !damaged && o.edits[was].version.Possible() {
		w.violate("doubt-won", "node %d key %d replaced edit %d with the doubtful edit %d", i, k, was, id)
	}
	if o.edits[was].renewed && sameContents(o.edits[id].version, o.edits[was].version) {
		if n.confirmed == nil {
			n.confirmed = map[int]bool{}
		}
		n.confirmed[was] = false
		for earlier := range n.confirmed { // one doubtful version after the other can have them
			if o.edits[earlier].key == k && sameContents(o.edits[id].version, o.edits[earlier].version) {
				n.confirmed[earlier] = !o.edits[id].renewed
			}
		}
		return // the contents were not damaged
	}
	if o.descends(was, id) && !w.allowed("went-back", reason{"the row was damaged", damaged || !o.edits[was].version.Possible()}, reason{"an edit on damage", o.onDamage(was, id) && hasLost(tx, o, was)}) {
		w.violate("went-back", "node %d key %d shows edit %d after its descendant %d", i, k, id, was)
	}
	if o.edits[id].madeOf == was && was != 0 && sameContents(o.edits[id].version, o.edits[was].version) {
		w.Stats["rows whose version alone was damaged, with no checksum"]++
		return // and nobody could notice
	}
	// Whoever saw an edit loses nothing with the damaged contents of it.
	of := o.edits[was].madeOf
	if !o.descends(id, was) && (of == 0 || !o.descends(id, of)) && !hasLost(tx, o, was) && !w.allowed("untold-loss",
		reason{"the row was damaged", damaged},
		reason{"forked", o.edits[was].forked},
		reason{"its record was damaged", w.spoiled(i, was)},
		reason{"history was damaged", w.excuse(was)}) {
		w.violate("untold-loss", "node %d key %d replaced edit %d with edit %d, whose writer never saw it, and recorded nothing", i, k, was, id)
	}
}

// onDoubt reports whether a version is doubtful, or an edit on top of such a one.
func (o *oracle) onDoubt(id int) bool {
	for ; id != 0; id = o.edits[id].parent {
		if o.edits[id].renewed {
			return true
		}
	}
	return false
}

// hasContents reports whether a node said that it has an edit of a key with some
// contents, or a later one. With synced, that is on its disk.
func (w *World) hasContents(node, k int, version replica.Version, synced bool) bool {
	return slices.ContainsFunc(w.oracle.edits, func(e edit) bool {
		has := e.claimed
		if synced {
			has = e.synced
		}
		return e.key == k && has&(1<<node) != 0 && sameContents(e.version, version)
	})
}

// hadContents reports whether a node had the contents of a doubtful version, as a
// version that was not damaged, before it lost its disk.
func (w *World) hadContents(node, id int) bool {
	e := &w.oracle.edits[id]
	return e.renewed && slices.ContainsFunc(w.oracle.edits, func(o edit) bool {
		return o.key == e.key && (o.ever&^o.synced)&(1<<node) != 0 && sameContents(o.version, e.version)
	})
}

func hasLost(tx replica.Tx, o *oracle, id int) (found bool) {
	days, _ := tx.LostDays()
	for _, day := range days {
		tx.Lost(day, func(l replica.LostRecord) bool {
			// The record of a damaged edit is about the doubtful version.
			same := l.Row.Version.Doubtful() && keyNumber(l.Row.Key) == o.edits[id].key && sameContents(o.edits[id].version, l.Row.Version)
			found = found || same || o.byRow[identity(l.Row)] == id
			return !found
		})
	}
	return found
}

// synced runs when a store reports a sync as done.
func (w *World) synced(i int) {
	w.look(i)
	n := w.nodes[i]
	for _, id := range n.view.dirty {
		w.oracle.mark(id, i, !n.lies)
	}
	n.view.dirty = n.view.dirty[:0]
}

// reload reads the whole table again after the disk of a node changed. With
// kept, everything that is there is on the disk.
func (w *World) reload(i int) {
	n, o := w.nodes[i], &w.oracle
	old := n.view.rows
	n.view = view{}
	o.unmark(i)
	w.must(n.raw.View(func(tx replica.Tx) error {
		n.strayed = [Keys]bool{}
		if _, _, err := tx.Strays(replica.Key{}, 1000, func(r replica.Row) bool {
			n.strayed[keyNumber(r.Key)] = true
			return true
		}); err != nil {
			return err
		}
		days, err := tx.LostDays()
		if err != nil {
			return err
		}
		for _, day := range days {
			if err := tx.Lost(day, func(l replica.LostRecord) bool {
				if id := o.byRow[identity(l.Row)]; id != 0 {
					n.view.addLost(id, l)
					o.mark(id, i, !n.lies)
				}
				return true
			}); err != nil {
				return err
			}
		}
		return tx.Changes(0, func(ch replica.Change) bool {
			k := keyNumber(ch.Key)
			id, ok := o.byRow[identity(ch.Row)]
			if !ok {
				id = o.byStamp[stampKey{k, ch.Version.Stamp}]
			}
			if id == 0 {
				id = o.damagedOn(i, k, ch.Version.Stamp)
			}
			if id == 0 {
				id = old[k] // damaged more than once
			}
			wrong := ch.Sealed && ch.Sum != ch.Row.Sum()
			if sealed, known := o.byRow[ch.Sum]; wrong && known {
				id = sealed // two edits can have one stamp, and the checksum is of one of them
				// No fault here changes the mark Sealed. With one, this checksum could be
				// the one of an earlier edit.
			}
			n.view.rows[k] = id
			n.view.damaged[k] = !ok || wrong
			n.find(k, w.moment) // an older page has it again
			// The disk can bring back a garbled row that a merge had replaced.
			// An edit on top of one has its damaged time, too.
			n.garbled[k] = o.garbled[k] && (n.garbled[k] || o.edits[id].onDamage || n.view.damaged[k])
			n.view.seq = ch.Seq
			o.mark(id, i, !n.lies)
			return true
		})
	}))
}

// spoiled reports whether the damaged record on a node was the one of the edit,
// or of an edit on top of it.
func (w *World) spoiled(node, id int) bool {
	for later := range w.nodes[node].spoiled {
		if w.oracle.descends(later, id) {
			return true
		}
	}
	return false
}

// durableWith counts the durable disks that have an edit. For a doubtful version, an
// edit with the same contents is as good.
func (w *World) durableWith(id int, but int) (count int) {
	e := &w.oracle.edits[id]
	for i := range w.durable {
		if i != but && w.counts(i) && (e.synced&(1<<i) != 0 || e.renewed && w.hasContents(i, e.key, e.version, true)) {
			count++
		}
	}
	return count
}

// answered checks an answer that a program got.
func (w *World) answered(i int, a replica.Answer) {
	n := w.nodes[i]
	p, ok := n.asked[a.ID]
	if !ok {
		w.violate("answer", "node %d answered the wait %d, which nobody has", i, a.ID)
		return
	}
	delete(n.asked, a.ID)
	if errors.Is(a.Err, replica.ErrSiteChanged) && p.site != n.site {
		w.Stats["waits ended by a new site"]++
		w.readAgain(i, p)
		return
	}
	if a.Err != nil {
		w.violate("answer", "node %d refused the wait of a program: %v", i, a.Err)
		return
	}
	w.Stats["waits answered"]++
	if !p.again {
		p.again = true
		n.told = append(n.told, p)
	}
	told := map[int]bool{}
	for _, k := range a.Overwritten {
		told[keyNumber(k)] = true
	}
	// Of more losses, a copy keeps only the numbers (maxTold), so it counts too many.
	if a.Unnamed > 0 && w.unharmed() && len(w.oracle.edits) <= 256/(replica.MaxPast+1) {
		w.violate("false-count", "node %d counts %d edits with no name, and no disk was ever damaged", i, a.Unnamed)
	}
	for _, id := range p.edits {
		e := &w.oracle.edits[id]
		// Nobody can send a damaged record, so no other disk has to have it.
		spoiled := (told[e.key] || a.Unnamed > 0) && w.recordUnreadable(i, id)
		// And nobody can send a row that is gone.
		lost := slices.ContainsFunc(w.descendants(id), func(later int) bool { return n.everLost[later] })
		gone := lost && (told[e.key] || a.Unnamed > 0 || n.goneBefore(p, id))
		reasons := []reason{{"told, and its record is damaged here", spoiled}, {"told, and the disk lost the row", gone},
			{"history was damaged", slices.ContainsFunc(w.descendants(id), w.oracle.claimedByDamage)}}
		if !w.untold(id) || a.Unnamed > 0 || told[e.key] {
			reasons = append(reasons, w.expired(id), w.claimed(id))
		}
		if damaged := w.recordDamaged(w.durableWith(id, -1), id); told[e.key] || a.Unnamed > 0 {
			reasons = append(reasons, reason{"told, and a peer lost its record", damaged.holds})
		} else if p.reread && w.lostKnown(i, id) {
			reasons = append(reasons, reason{"read again, and a peer lost its record", damaged.holds})
		} else if damaged.holds {
			reasons = append(reasons, reason{"it is still the row here, and a record of its loss was damaged", w.oracle.descends(w.nodes[i].view.rows[e.key], id)})
		}
		if p.reread && !spoiled {
			reasons = append(reasons, reason{"read again, and its record is damaged here", w.recordUnreadable(i, id)})
		}
		if has := w.durableWith(id, -1); w.tooFew("early-ack", i, id, has, reasons...) {
			w.violate("early-ack", "node %d reports edit %d on key %d as durable, and %d durable disks have it", i, id, e.key, has)
		}
		if spoiled || gone {
			continue
		}
		w.oracle.told[id] = true
		if p.reread {
			// The manual says that such an answer names no row that lost, but each
			// one that is doubtful. When it was, and lost, the answer is no yes. An
			// edit on top of a doubtful one is an edit like any other, and so is a whole
			// version with the same contents.
			row := n.view.rows[e.key]
			if doubtful := w.oracle.edits[row].version.Doubtful(); !told[e.key] && a.Unnamed == 0 && !a.Replaced &&
				(doubtful || e.version.Doubtful() && len(w.descendants(id)) == 1 && !w.oracle.descends(row, id) && !n.confirmed[id]) {
				w.violate("untold-doubt", "node %d says that edit %d on key %d is durable, which was doubtful when its program read it again or is now, and does not name it", i, id, e.key)
			}
			if w.unread(e) {
				w.violate("untold-damage", "nobody can read edit %d on key %d, which its program read again on node %d and waited for", id, e.key, i)
			}
			continue
		}
		w.oracle.acked = append(w.oracle.acked, id)
		if !told[e.key] {
			w.checkTold(i, id, a.Unnamed > 0)
		}
	}
	for k := range told {
		w.Stats["edits told as overwritten"]++
		lost, run := false, false
		for _, id := range p.edits {
			e := &w.oracle.edits[id]
			lost = lost || e.key == k && w.later(id, func(e *edit) bool { return e.lost })
			run = run || w.lostRun(k, e.stamp)
		}
		row := n.view.rows[k]
		for row >= n.begun {
			row = w.oracle.edits[row].parent // the answer is from before that edit
		}
		if p.from == p.through && w.oracle.edits[row].version.Doubtful() {
			w.Stats["doubtful rows named"]++
			continue
		}
		if !lost {
			w.Stats["rows named with no need"]++
		}
		if !lost && !w.allowed("false-overwrite",
			reason{"a run of numbers lost", run}) {
			w.violate("false-overwrite", "node %d reports key %d as overwritten, and no edit of the program lost", i, k)
		}
	}
}

// unlost reports whether no disk went back in time or came back empty so far.
func (w *World) unlost() bool {
	for _, loss := range []string{"disks that lie", "disks wiped", "old images restored", "old images restored unnoticed", "counters set back"} {
		if w.Stats[loss] > 0 {
			return false
		}
	}
	return true
}

// unharmed reports whether no disk had any damage so far.
func (w *World) unharmed() bool {
	for _, damage := range []string{"bits flipped", "bits flipped in a version", "bits flipped in a leaf", "bits flipped in a lost record", "bits flipped in a site",
		"bits flipped in a table and not in its index", "rows without a version", "rows lost", "versions lost", "rows and versions lost"} {
		if w.Stats[damage] > 0 {
			return false
		}
	}
	return true
}

// goneBefore reports whether an edit had left its row before the program asked, by
// the loss of the row or by a later edit. Then the answer can only guess whose
// number is missing.
func (n *node) goneBefore(p program, id int) bool {
	return slices.Contains(p.goneBefore, id)
}

// readAgain does what the manual says for a program whose copy has another site. It
// reads its rows, and waits for everything that the copy has when they are there.
func (w *World) readAgain(i int, p program) {
	n := w.nodes[i]
	var there []int
	for _, id := range p.edits {
		// It sees the contents, and not whose edit they are or that they are doubtful.
		k := w.oracle.edits[id].key
		if row := n.view.rows[k]; row != 0 && sameContents(w.oracle.edits[row].version, w.oracle.edits[id].version) && (!n.view.damaged[k] || n.garbled[k] || n.strayed[k]) {
			there = append(there, row)
		}
	}
	if len(there) > 0 {
		w.Stats["programs that read their rows again"]++
		seq := w.seq(i)
		n.asks = append(n.asks, program{site: n.site, from: seq, through: seq, edits: there, again: true, reread: true})
	}
}

// checkTold checks an answer that does not name the row of an edit.
func (w *World) checkTold(i, id int, unnamed bool) {
	n, e := w.nodes[i], &w.oracle.edits[id]
	row := n.view.rows[e.key]
	for _, l := range append(slices.Collect(maps.Values(n.unreadable)), n.view.lost...) {
		if (l.id == id || w.oracle.descends(l.id, id) && !w.oracle.descends(row, id)) && !w.allowed("untold-overwrite", w.claimed(id),
			reason{"an edit was made on a damaged version", w.oracle.builtOnDamage(l.id, id)},
			reason{"expired", l.day <= w.today()-29}) {
			w.violate("untold-overwrite", "node %d has a lost record of edit %d on key %d or of one on top of it, and the answer to its writer does not say so", i, id, e.key)
		}
	}
	if w.unread(e) && !unnamed {
		w.violate("untold-damage", "nobody can read edit %d on key %d, and the answer of node %d to its writer does not say so", id, e.key, i)
	}
	// The disk of the writer is enough when one copy is, so nobody waits for a
	// receipt.
	if w.lostOnArrival(i, id) && !w.allowed("untold-arrival",
		reason{"a peer lost the greater version and took the edit again", e.retaken&^(1<<i)&(1<<w.durable-1) != 0},
		reason{"the row here is built on it", row != id && w.oracle.descends(row, id) && !n.view.hasLost(row)},
		reason{"expired", e.lost && e.day <= w.today()-29},
		reason{"one copy is enough", w.copies == 1 && w.counts(i)}) {
		w.violate("untold-arrival", "each peer that took edit %d on key %d had a greater one, and the answer of node %d to its writer does not say so", id, e.key, i)
	}
}

// recordUnreadable reports whether a node has a damaged record of an edit, or of one
// on top of it, which stands for both.
func (w *World) recordUnreadable(i, id int) bool {
	for later := range w.nodes[i].unreadable {
		if later == id || w.oracle.descends(later, id) {
			return true
		}
	}
	return false
}

// lostOnArrival reports whether every durable peer that took the edit had a
// greater version already. Each of them said so in its receipt.
func (w *World) lostOnArrival(i, id int) bool {
	e := &w.oracle.edits[id]
	peers := e.ever &^ (1 << i) & (1<<w.durable - 1)
	return peers != 0 && peers&^e.beaten == 0
}

// lostRun reports whether a version of a key lost whose runs contain the number of
// an edit of another row, or that was built on more edits than it can name.
func (w *World) lostRun(k int, s replica.Stamp) bool {
	return slices.ContainsFunc(w.oracle.edits, func(e edit) bool {
		return e.key == k && e.lost && (e.version.Saw(s) || len(e.version.Past) >= replica.MaxPast)
	})
}

// claim is what a copy had when it began a comparison.
type claim struct {
	rows    [Keys]int
	damaged [Keys]bool
	lost    []lostEdit
	step    int
}

// compared checks the claim at the end of a comparison.
func (w *World) compared(i int, r replica.Compared) {
	n := w.nodes[i]
	peer := nodeNumber(r.Peer)
	begin, ok := n.claims[claimKey{peer, r.Begun}]
	if !ok {
		w.violate("compared", "node %d finished a comparison with node %d that it never began", i, peer)
		return
	}
	delete(n.claims, claimKey{peer, r.Begun})
	w.checkWhole(i, peer, begin, r)
	if !r.Complete {
		w.Stats["comparisons incomplete"]++
		return
	}
	w.Stats["comparisons complete"]++
	check := func(id int, what string, reasons ...reason) {
		if e := &w.oracle.edits[id]; id != 0 && e.claimed&(1<<peer) == 0 && !w.allowed("false-equal", append(reasons, w.historyDamaged(id), w.forked(id), w.expired(id),
			reason{"the peer lost its disk after its answer", w.nodes[peer].replaced >= begin.step && (w.had(peer, id) || w.hadContents(peer, id))},
			reason{"the record was damaged at the peer", w.spoiled(peer, id)},
			w.lostSince(peer, begin.step, id))...) {
			w.violate("false-equal", "node %d finished a comparison with node %d, which does not have the %s of edit %d on key %d", i, peer, what, id, e.key)
		}
	}
	for k, id := range begin.rows {
		// A copy answers with its checksums, before it reads the contents.
		check(id, "row",
			reason{"the row was damaged", begin.damaged[k]},
			reason{"the contents were not damaged", w.oracle.edits[id].renewed && w.hasContents(peer, k, w.oracle.edits[id].version, false)},
			reason{"the row was damaged since", n.flipped[k] >= begin.step},
			// Damage took it from the peer after its answer, or one on top of it. The
			// peer is not whole, so its own comparisons bring the edit back.
			reason{"damage took the row from the peer", w.later(id, func(e *edit) bool { return e.flipped&(1<<peer) != 0 }) && !w.saysWhole(peer)})
	}
	for _, l := range begin.lost {
		check(l.id, "lost record")
	}
}

// checkUnsent runs when a copy says that it has no unsent edit.
func (w *World) checkUnsent(i int) {
	for k, id := range w.nodes[i].view.rows {
		e := &w.oracle.edits[id]
		elsewhere := e.ever&^(1<<i) != 0
		for j := range w.nodes {
			elsewhere = elsewhere || e.renewed && j != i && w.hasContents(j, k, e.version, false)
		}
		if id != 0 && e.node == i && !elsewhere && !w.allowed("forgotten-unsent", w.lostHere(i, id)) {
			w.violate("forgotten-unsent", "node %d says that every edit was sent, and no other node ever had edit %d on key %d", i, id, k)
		}
	}
}

// checkEvict runs when a copy says that it can be away. Its disk stays, so the
// rows that it names have to be on enough other durable disks, or on the one of
// their writer, which sends them itself.
func (w *World) checkEvict(i int) {
	linked := 0
	for j := range w.durable {
		if j != i && w.counts(j) && !w.nodes[i].apart[j] {
			linked++
		}
	}
	if linked < w.copies {
		w.violate("unsafe-eviction", "node %d says that it can be away, and is linked to %d other durable nodes", i, linked)
	}
	check := func(id int, what string, but int) {
		e := &w.oracle.edits[id]
		n := w.nodes[e.node]
		linked := what == "row" && e.node != i && !w.nodes[i].apart[e.node]
		if has := w.durableWith(id, but); id != 0 && w.tooFew("unsafe-eviction", i, id, has, w.expired(id), w.lostHere(i, id), w.recordDamaged(has, id),
			reason{"its writer has it", linked && e.claimed&(1<<e.node) != 0},
			reason{"the file of its writer went back and nobody noticed", linked && (n.lies || n.forked) && w.had(e.node, id)},
			reason{"damage took an edit that was not durable from its writer", linked && !w.toldDurable(id) && w.nodes[i].said[e.node] == e.stamp.Site && w.tookFrom(e.node, id)},
			// This disk stays, so it counts. The writer takes another site when it finds the
			// damage, and the reason ends when this node hears of that.
			reason{"damage took a durable edit from its writer", linked && w.toldDurable(id) && w.durableWith(id, -1) >= w.copies-1 && w.nodes[i].said[e.node] == e.stamp.Site && w.tookFrom(e.node, id)},
			reason{"its writer lost its disk and is not heard yet", linked && n.replaced > e.step && w.nodes[i].heard[e.node] <= n.replaced}) {
			w.violate("unsafe-eviction", "node %d says that it can be away, and %d other durable disks have the %s of edit %d on key %d", i, has, what, id, e.key)
		}
	}
	for _, id := range w.nodes[i].view.rows {
		check(id, "row", i)
	}
	// The condition does not wait for the records that other nodes made, also of edits
	// from here, because those edits lost to a later one and the disk stays. But an edit
	// that a program was told is durable has its copies, this disk counted.
	for _, l := range w.nodes[i].view.lost {
		if w.toldDurable(l.id) {
			w.Stats["durable edits that lost, at an eviction"]++
			check(l.id, "lost record", -1)
		}
	}
}

// lostKnown reports whether a node has a record of the loss of an edit, or of one on top.
func (w *World) lostKnown(i, id int) bool {
	return slices.ContainsFunc(w.descendants(id), w.nodes[i].view.hasLost)
}

// tookFrom reports whether damage took an edit from the disk of a node: the row with its
// version, and nobody found that yet, or the contents, or the version alone. The node can
// also have had only the lost record of the edit.
func (w *World) tookFrom(node, id int) bool {
	return w.lostHere(node, id).holds || w.spoiled(node, id) || w.had(node, id) && w.later(id, func(e *edit) bool { return e.flipped&(1<<node) != 0 })
}

func (w *World) toldDurable(id int) bool {
	for _, later := range w.descendants(id) {
		if w.oracle.told[later] {
			return true
		}
	}
	return false
}

// descendsFromLost reports whether the disk of a node lost an edit, or one on top of it.
func (w *World) descendsFromLost(i, id int) bool {
	for lost := range w.nodes[i].everLost {
		if w.oracle.descends(lost, id) {
			return true
		}
	}
	return false
}

// checkSafe runs when a copy says that it can be removed.
func (w *World) checkSafe(i int) {
	if w.nodes[i].schema < len(Schemas)-1 {
		w.Stats["reports of a safe removal with an older schema"]++
	}
	check := func(id int, what string) {
		if has := w.durableWith(id, i); id != 0 && w.tooFew("unsafe-removal", i, id, has, w.expired(id), w.recordDamaged(has, id), w.lostHere(i, id)) {
			w.violate("unsafe-removal", "node %d says that it can be removed, and %d other durable disks have the %s of edit %d on key %d", i, has, what, id, w.oracle.edits[id].key)
		}
	}
	for _, id := range w.nodes[i].view.rows {
		check(id, "row")
	}
	for _, l := range w.nodes[i].view.lost {
		check(l.id, "lost record")
	}
}

func (w *World) violate(kind, format string, args ...any) {
	if w.Failure == "" {
		w.Failure = kind + ": " + fmt.Sprintf(format, args...)
	}
}

func (w *World) must(err error) {
	if err != nil {
		w.violate("error", "%v", err)
	}
}
