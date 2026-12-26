package main

import (
	"log/slog"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// Somebody who deletes the DatabaseCopy of a node says that this copy is
// gone. The agent of the node makes it true when that loses nothing: no pod
// mounts the copy, the node is not a durable one, and enough durable copies
// have everything that it has. The files go to kept/ for 30 days. Otherwise
// the agent makes the object again and says why.
//
// A copy that just opened has not compared yet, so it waits for that, but no
// longer than a minute: a copy that can have the only edits has to be visible. An
// object that came back for this reason goes when the edits are elsewhere. The
// agent then gives SafeToRemove the reason DeletedBefore, and the operator deletes
// the object, unless a mount changed it first.
//
// See removalanswers.go for what the other durable nodes have to answer first.

// The reasons for a new DatabaseCopy in the place of a deleted one.
const (
	copyMounted   = "CopyIsMounted"
	copyDurable   = "NodeIsDurable"
	copyNotSafe   = "EditsNotHeldElsewhere"
	copyRemoved   = "CopyRemoved"
	keptByMounted = "The DatabaseCopy was deleted, and the copy stays, because a pod mounts it. Delete it again when no pod does"
	keptByDurable = "The DatabaseCopy was deleted, and the copy stays, because spec.durable.nodeSelector of the Database matches this node"
	keptByEdits   = "The DatabaseCopy was deleted, and the copy stays, because too few other durable copies are known to have all of its rows now. When they have them, the copy goes by itself, unless a pod mounts it before that"
)

// keptCopy is why a copy stays, for the Event on the next DatabaseCopy.
type keptCopy struct{ reason, message string }

// objectDeleted decides about a copy whose DatabaseCopy is gone. It needs the
// lock.
//
// A durable copy confirms edits, and that needs the object, so its links end
// at once. Another copy keeps them until the answer, because only a peer that
// is linked shows what it holds. Nobody counts what it confirms.
func (a *nodeAgent) objectDeleted(d *database) {
	switch {
	case d.leaving && d.board.read().open:
	case d.facts.Durable:
		a.keep(d, keptCopy{copyDurable, keptByDurable})
	case a.inUse(d):
		a.keep(d, keptCopy{copyMounted, keptByMounted})
	case !d.board.read().open && a.waited(d):
		a.keep(d, keptCopy{copyNotSafe, keptByEdits})
	case !d.board.read().open:
		// The copy asks again when it is open.
	case !a.cluster.databases.Ready() || !a.cluster.nodes.Ready():
		// The node can be a durable one by now. The first view that is ready
		// asks again.
	default:
		d.leaving = true
		first := d.deleted.IsZero()
		d.box.do(func(l *live) error {
			if first || l.removalAsked == 0 {
				if err := l.askRemoval(); err != nil {
					return err
				}
			}
			began := time.Now()
			answers, err := l.removalAnswers()
			safe := answers.held && !l.wants.mounted
			// The board can be older than a file that was just set aside.
			needed, failed := a.state.needed(d.uid)
			safe = safe && failed == nil && len(needed) == 0
			if err == nil && safe && time.Since(answers.last) > answersFresh {
				safe, err = false, l.askRemoval()
			}
			now, _, last := d.lastPod()
			if err != nil || !now && !began.After(last) {
				// The copy opens again, or a pod was here during the count. Ask again then.
				a.mu.Lock()
				d.leaving = false
				a.mu.Unlock()
				nudge(a.cluster.wake)
				return err
			}
			a.leave(d, safe)
			return nil
		})
	}
}

// waited reports whether a copy had its time to compare. The first call begins it.
func (a *nodeAgent) waited(d *database) bool {
	if d.deleted.IsZero() {
		d.deleted = time.Now()
		time.AfterFunc(a.cfg.Pace.Decide, func() { nudge(a.cluster.wake) })
	}
	return time.Since(d.deleted) >= a.cfg.Pace.Decide
}

// undecided is whether the copy still has to find out. The loop of the copy says when
// it knows more.
func (d *database) undecided() bool {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	return !d.deleted.IsZero()
}

func (a *nodeAgent) keep(d *database, why keptCopy) {
	d.log.Warn("Keeping a copy whose DatabaseCopy was deleted", "reason", why.reason)
	d.leaving, d.kept, d.deleted = false, why, time.Time{}
	if why.reason == copyNotSafe {
		a.askedInVain(d)
	}
	d.facts.Registered = false
	d.facts.Unwanted = why.reason == copyNotSafe
}

// leave takes the answer of the copy.
func (a *nodeAgent) leave(d *database, safe bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d.leaving = false
	if a.stopping || a.databases[d.uid] != d || d.gone {
		return
	}
	if a.copyOf(d, a.cluster.copies.View, a.cfg.Node) != nil {
		return // Somebody made it again.
	}
	switch {
	case d.facts.Durable:
		a.keep(d, keptCopy{copyDurable, keptByDurable})
	case !safe && !a.waited(d):
		// Each comparison asks again, and so do each count and the end of the time. A row
		// that comes meanwhile can make the answer false for a moment.
		return
	case !safe:
		a.keep(d, keptCopy{copyNotSafe, keptByEdits})
	case !a.claim(d):
		a.keep(d, keptCopy{copyMounted, keptByMounted})
	default:
		a.remove(d)
		return
	}
	a.announce()
	a.tell(d)
	nudge(d.publish)
}

// remove takes the copy away from this node. Until its files are moved, a
// mount has to wait, because it would find them.
func (a *nodeAgent) remove(d *database) {
	slog.Info("Removing a copy whose DatabaseCopy was deleted", "database", d.facts.Namespace+"/"+d.facts.Name, "databaseUID", d.uid)
	delete(a.databases, d.uid)
	a.removing[d.uid] = true
	a.metrics.forget(d)
	a.recorder.Normal(events.ObjectReference{APIVersion: sqlite.APIVersion, Kind: "Database", Namespace: d.facts.Namespace, Name: d.facts.Name, UID: d.uid.String()},
		copyRemoved, "The node "+a.cfg.Node+" removed its copy, because its DatabaseCopy was deleted. The files stay on the node for 30 days")
	a.announce()
	d.box.finish(removeNow)
}

// takeKept gives the reason once, for the Event on the new DatabaseCopy.
func (d *database) takeKept() (why keptCopy) {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	why, d.kept = d.kept, keptCopy{}
	return why
}
