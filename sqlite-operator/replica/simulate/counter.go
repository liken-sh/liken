package simulate

import (
	"errors"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// counterFault is a change counter that another process set back while the agent
// runs. It is between the store and the agent, so every Disk has it. The edits
// of the programs keep their true numbers, so a history does not say what a
// number that was used twice does. The start of the store repairs that.
type counterFault struct {
	by int64 // how far, or zero
	// contradicts is whether the store can tell, because only the counter went
	// back, and not what the store keeps beside it.
	contradicts bool
	read        int64 // the greatest counter that the agent read
	seen        bool  // the agent read the wrong one
}

var errContradiction = errors.New("the change counter is not the number of the edits")

// state is what the agent gets for the state of the store.
func (f *counterFault) state(st replica.State) (replica.State, error) {
	if f.by > 0 && !f.contradicts && st.Seq-f.by >= f.read {
		f.by = 0 // edits raised it past everything that the agent knows, so nobody can tell
	}
	if f.by == 0 {
		f.read = max(f.read, st.Seq)
		return st, nil
	}
	f.seen = true
	if f.contradicts {
		return replica.State{}, errContradiction
	}
	st.Seq -= f.by
	return st, nil
}

// setBack sets the counter of a node back.
func (w *World) setBack(i int, s Step) {
	n := w.nodes[i]
	seq := w.seq(i)
	if n.back.by > 0 || seq == 0 {
		return
	}
	w.Stats["counters set back"]++
	n.back.by, n.back.contradicts = 1+int64(s.A)%seq, s.B/7%2 == 1
	w.log("      node %d: the counter goes back by %d from %d", i, n.back.by, seq)
}

// stopped handles the error of an agent. It reports whether a fault explains the
// error, and then the agent starts again.
func (w *World) stopped(i int, err error) bool {
	n := w.nodes[i]
	switch {
	case errors.Is(err, errFull):
		w.Stats["agents stopped by a full disk"]++
		w.must(n.disk.Kill())
	case n.back.seen && (errors.Is(err, replica.ErrWentBack) || errors.Is(err, errContradiction)):
		w.Stats["agents stopped by a counter"]++
		w.must(n.disk.Kill())
		w.repairCounter(i)
	default:
		w.must(err)
		if n.back.seen {
			w.violate("counter-went-back", "node %d read a change counter that went back by %d, and went on", i, n.back.by)
		}
		return false
	}
	w.boot(i)
	return true
}

// repairCounter does what the start of the store does then: nothing counts as
// sealed or as confirmed any more, and the node needs another site.
func (w *World) repairCounter(i int) {
	n := w.nodes[i]
	raw, err := n.disk.Open(n.site)
	w.must(err)
	w.must(raw.Update(func(tx replica.Tx) error {
		st, err := tx.State()
		if err != nil {
			return err
		}
		st.SealedThrough, st.HeldThrough = 0, 0
		return tx.SetState(st)
	}))
	n.newSite = true
}
