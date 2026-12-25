package main

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestACopyThatOpensAgainOnALivingLink got an edit, and forgets it before it
// stored it. The link stays, so only the new session says to the other node that
// its edit did not arrive.
func TestACopyThatOpensAgainOnALivingLink(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.Collect, w.pace.Memory = time.Hour, 100*time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.becomesWhole()
	a.set("stored", 1)
	b.sees("stored", 1)
	seq := a.set("held", 2)
	var forgot atomic.Bool
	eventually(t, "the copy opens again", func() bool {
		b.ask(func(l *live) error {
			if len(l.held) == 0 || forgot.Swap(true) {
				return nil
			}
			return store.ErrMemory
		})
		return forgot.Load()
	})
	a.notify().durable(seq)
	b.sees("held", 2)
}
