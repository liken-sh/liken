package simulate

import (
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The faults that take the checksum of an edit away after it left. When a bit of the row
// flips after that, and before the agent seals it again, nobody can notice.
const (
	lieUnchecked    = "a disk lied about the checksum"
	listUnchecked   = "the list with the checksum was lost"
	olderUnchecked  = "the checksum was in the newer file"
	unseenUnchecked = "the checksum was in the newer file, and nobody noticed the older one"
)

// uncheck notes the edits whose checksum a fault took away on a node. The disk already is
// as the fault left it, and the agent did not start again yet. A lost list matters from
// the start of the next agent on, because the one before still has it in its memory.
func (w *World) uncheck(i int, fault string) {
	n := w.nodes[i]
	raw, err := n.disk.Open(n.site)
	w.must(err)
	w.must(raw.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(ch replica.Change) bool {
			k := keyNumber(ch.Key)
			id := w.oracle.byStamp[stampKey{k, ch.Version.Stamp}]
			if id == 0 && n.garbled[k] {
				id = n.view.rows[k] // the damage is in the stamp
			}
			if e := w.oracle.edits[id]; e.checked&(1<<i) != 0 && !ch.Sealed && !n.onList(ch) {
				e.unchecked = uncheckedBy{i, fault}
				w.oracle.edits[id] = e
				w.unnoticed(i, ch, id) // when the bit flipped before the fault
			}
			return true
		})
	}))
}

// unnoticed notes the damaged contents of a row that has no checksum any more. No copy
// can tell them from an edit, unless no trigger writes such a version. So they are one from
// here on, with the history of the real one.
func (w *World) unnoticed(i int, ch replica.Change, of int) (id int) {
	o, sum := &w.oracle, identity(ch.Row)
	e := o.edits[of]
	if by := e.unchecked; by.fault != "" && by.node == i && !ch.Sealed && !w.nodes[i].onList(ch) && o.byRow[sum] == 0 && ch.Version.Possible() && !ch.Version.Doubtful() {
		at := stampKey{e.key, ch.Version.Stamp} // the damage can be in there too
		real := o.byStamp[at]
		id = o.add(edit{key: e.key, node: i, parent: e.parent, step: w.moment, stamp: ch.Version.Stamp, forked: e.forked, version: ch.Version, madeBy: by.fault, madeOf: of}, sum)
		o.edits[of].damaged = append(o.edits[of].damaged, id)
		for later := range o.edits {
			if l, made := o.edits[later], &o.edits[id]; later != of && o.descends(later, of) {
				made.synced, made.claimed, made.ever = made.synced|l.synced, made.claimed|l.claimed, made.ever|l.ever
			}
		}
		if real != 0 {
			o.byStamp[at] = real
		}
	}
	return id
}

// flippedUnchecked does that right after a bit of a row flipped.
func (w *World) flippedUnchecked(i, k int) {
	n := w.nodes[i]
	was := n.view.rows[k]
	w.must(n.raw.View(func(tx replica.Tx) error {
		ch, ok, err := tx.Row(keyOf(k))
		if ok {
			if id := w.unnoticed(i, ch, was); id != 0 {
				n.view.rows[k], n.view.damaged[k] = id, false
				n.view.dirty = append(n.view.dirty, id)
			}
		}
		return err
	}))
}

// uncheckedRows counts the rows of a node whose checksum is gone: the list is lost, or the
// last list says that the store had every checksum up to a number.
func (w *World) uncheckedRows(i int) (count int) {
	n := w.nodes[i]
	var sealed replica.Unsealed
	for _, u := range n.unsealed {
		if u.Sum == (replica.Sum{}) {
			sealed = u
		}
	}
	w.must(n.raw.View(func(tx replica.Tx) error {
		st, err := tx.State()
		if err != nil {
			return err
		}
		own, err := tx.Own(sealed.Site)
		if err != nil {
			return err
		}
		return tx.Changes(0, func(ch replica.Change) bool {
			later := sealed.Site != st.Site && ch.Version.Site == st.Site // after a boot
			if !ch.Sealed && (n.listLost || own && ch.Seq <= sealed.Seq && !later && !n.onList(ch)) {
				count++
			}
			return true
		})
	}))
	return count
}

// checkUnchecked checks that the first event after the start tells how many rows had a
// checksum that is gone, and that a list is lost.
func (w *World) checkUnchecked(i, want int, lost bool, alerts []replica.Alert) {
	got, told := 0, false
	for _, a := range alerts {
		if a.Kind == replica.AlertUnchecked {
			got, told = got+a.Count, true
		}
	}
	if got > want && !w.nodes[i].raced || lost && !told ||
		got < want && !(len(w.oracle.edits) > w.nodes[i].begun && got == want-1) { // an edit during the event can replace one of them
		w.violate("unchecked-not-told", "node %d tells of %d rows with no checksum, and there were %d", i, got, want)
	}
}

// onList reports whether the file of the agent has the checksum of a row.
func (n *node) onList(ch replica.Change) bool {
	return !n.listLost && slices.ContainsFunc(n.unsealed, func(u replica.Unsealed) bool { return u.Seq == ch.Seq && u.Sum != replica.Sum{} })
}

// relists reports whether the number of a new edit has the checksum of another one on
// the list. That takes an older file that nobody noticed. Every copy must then take the
// edit for damaged, because damage to a row looks the same.
func (n *node) relists(ch replica.Change) bool {
	return slices.ContainsFunc(n.unsealed, func(u replica.Unsealed) bool {
		return u.Seq == ch.Seq && u.Site == ch.Version.Site && u.Sum != replica.Sum{} && u.Sum != ch.Row.Sum()
	})
}
