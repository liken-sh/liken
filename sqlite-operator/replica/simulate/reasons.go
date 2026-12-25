package simulate

import (
	"reflect"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// reason is a case in which a property says nothing. Each one can hide a fault,
// so the oracle counts the times when a property would have failed and this was
// the only reason. A history in testdata/reasons shows that it is needed: the
// property fails there when the reason does not count.
type reason struct {
	name  string
	holds bool
}

// allowed reports whether one of the reasons holds for a property that would
// fail without them.
func (w *World) allowed(property string, reasons ...reason) bool {
	count, name := 0, ""
	for _, r := range reasons {
		if full := property + ": " + r.name; r.holds && full != w.without {
			count, name = count+1, full
		}
	}
	if count == 1 {
		w.Stats["allowed "+name]++
	}
	return count > 0
}

// expired is when the lost record of an edit, or of one on top of it, is so old
// that a node may have dropped it.
func (w *World) expired(id int) reason {
	return reason{"expired", w.later(id, func(e *edit) bool { return e.lost && e.day <= w.today()-29 })}
}

// forked is when the site of an edit, or of one on top of it, used its number
// twice and nobody could notice.
func (w *World) forked(id int) reason {
	return reason{"forked", w.later(id, func(e *edit) bool { return e.forked })}
}

// recordDamaged is when the disk that faults may damage lost the record of an
// edit, and no scrub found that yet. It explains one missing disk.
func (w *World) recordDamaged(has, id int) reason {
	return reason{"a record was damaged", has >= max(1, w.copies-1) && w.victim >= 0 && w.spoiled(w.victim, id)}
}

// historyDamaged is when a damaged history took an edit away, or claims one on top
// of it. The edit is gone with the later one, because a version is a whole row.
func (w *World) historyDamaged(id int) reason {
	return reason{"history was damaged", slices.ContainsFunc(w.descendants(id), func(later int) bool {
		return later == id && w.excuse(id) || w.oracle.claimedByDamage(later)
	})}
}

// claimed is when an old file came back and nobody noticed, so the site of the
// edit used a number again that a history already covers. The edit with that
// history takes this one for seen, and its writer never saw it.
func (w *World) claimed(id int) reason {
	o := &w.oracle
	e := &o.edits[id]
	return reason{"claimed after an old file came back", e.forked && slices.ContainsFunc(o.edits, func(other edit) bool {
		return other.key == e.key && other.version.Saw(e.stamp) && !o.descends(other.parent, id) && other.stamp != e.stamp
	})}
}

// later reports whether something is true of an edit or of one on top of it.
func (w *World) later(id int, is func(*edit) bool) bool {
	for later := id; later < len(w.oracle.edits); later++ {
		if w.oracle.descends(later, id) && is(&w.oracle.edits[later]) {
			return true
		}
	}
	return false
}

// had reports whether a node had an edit at some time and does not have it on its
// disk now.
func (w *World) had(node, id int) bool {
	e := &w.oracle.edits[id]
	return e.ever&^e.synced&(1<<node) != 0
}

// lostHere is when the disk of a node lost the row of an edit, or its version, and
// no scrub found that yet.
func (w *World) lostHere(i, id int) reason {
	n := w.nodes[i]
	holds := false
	if n.lost[w.oracle.edits[id].key] != 0 {
		for lost := range n.everLost { // it can lose the next edit of the row too
			holds = holds || w.oracle.descends(lost, id)
		}
	}
	return reason{"the disk lost the row", holds}
}

// lostSince is lostHere at some time since a step. An older edit, or a new one, can
// be in the place of the row already.
func (w *World) lostSince(i, step, id int) reason {
	here := w.lostHere(i, id)
	here.holds = here.holds || w.nodes[i].foundSince(step, func(lost int) bool { return w.oracle.descends(lost, id) })
	return here
}

// everLostAt reports whether the disk of a node lost a row of a key at some time.
// An older edit of a peer can be in its place since.
func (w *World) everLostAt(i, key int) bool {
	for l := range w.nodes[i].everLost {
		if w.oracle.edits[l].key == key {
			return true
		}
	}
	return false
}

// tooFew reports whether too few durable disks have an edit that a node calls
// safe. The promise is for fewer than copies damaged disks, so one can be
// missing. It cannot when the node has an answer from every agent that started
// on a new disk, because the node must then have forgotten the old ones.
func (w *World) tooFew(property string, i, id, has int, reasons ...reason) bool {
	if has >= w.copies {
		return false
	}
	lies, lost, unheard, damaged := false, false, false, false
	if v := w.victim; v >= 0 && has == w.copies-1 {
		e := &w.oracle.edits[id]
		lies = w.nodes[v].lies && (w.had(v, id) && e.claimed&(1<<v) != 0 || e.renewed && w.hasContents(v, e.key, e.version, false))
		for l := range w.nodes[v].everLost {
			lost = lost || w.oracle.descends(l, id)
		}
		// The repair can be on the disk before a power cut, and the true version is not back yet.
		damaged = !lost && w.had(v, id) && w.later(id, func(e *edit) bool { return e.flipped&(1<<v) != 0 }) && !w.saysWhole(v)
		for v, n := range w.nodes[:w.durable] {
			unheard = unheard || n.replaced > 0 && w.nodes[i].heard[v] <= n.replaced && w.had(v, id)
		}
	}
	return !w.allowed(property, append(reasons, reason{"a disk lies", lies}, reason{"the disk of another node lost the row", lost}, reason{"a new disk is not heard yet", unheard}, reason{"damage took the row from another node", damaged})...)
}

// invented reports whether nobody wrote the contents and they are no doubtful
// version of damaged contents or of a row with no version.
func (w *World) invented(i, k int, version replica.Version, site int64) bool {
	return version.Site != site && version.Site != w.nodes[i].site || !version.Doubtful() || !w.nodes[i].strayed[k] && !w.unreadable(i, k)
}

// unreadable reports whether the row of a node is damaged. An edit on top of a
// damaged version is too, when it took over a number that no edit can have.
func (w *World) unreadable(i, k int) bool {
	n := w.nodes[i]
	return n.view.damaged[k] || !w.oracle.edits[n.view.rows[k]].version.Possible()
}

func sameContents(a, b replica.Version) bool {
	return a.Dead == b.Dead && reflect.DeepEqual(slices.Clip(a.Columns), slices.Clip(b.Columns))
}
