package main

import (
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// gate is the store that a replica.Copy gets. It puts off the sync, so that
// several events share one: the owner syncs before anything leaves the node.
// It also moves the log into the database, and counts.
type gate struct {
	*store.Store
	// unsynced is whether the logic asked for a sync since the last one.
	unsynced bool
	// checkpointAt is how many pages the log can have before the next
	// checkpoint.
	checkpointAt int
	blocked      int64 // checkpoints that a reader held up
	checking     bool  // the reader can be the check of the indexes
	held         func(time.Duration)
	used         bool      // whether the connections can be open since the last rest
	restAt       time.Time // when they close, zero while they are closed
	turn         turn
}

// checkpointPages is under the 1,000 at which SQLite makes a program move the
// log in its own commit, with two syncs.
const checkpointPages = 500

func newGate(s *store.Store, held func(time.Duration)) *gate {
	return &gate{Store: s, checkpointAt: checkpointPages, held: held, used: true}
}

func (g *gate) Sync() error {
	g.unsynced = true
	return nil
}

func (g *gate) View(f func(replica.Tx) error) error {
	g.used = true
	return g.Store.View(f)
}

func (g *gate) Update(f func(replica.Tx) error) error {
	_, err := g.update(func(f func(replica.Tx) error) (bool, error) { return true, g.Store.Update(f) }, f)
	return err
}

func (g *gate) TryUpdate(f func(replica.Tx) error) (bool, error) {
	return g.update(g.Store.TryUpdate, f)
}

func (g *gate) update(with func(func(replica.Tx) error) (bool, error), f func(replica.Tx) error) (bool, error) {
	g.used = true
	time.Sleep(time.Until(g.turn.until))
	var began time.Time
	ran, err := with(func(inner replica.Tx) error {
		began = time.Now()
		if err := g.turn.begins(inner); err != nil {
			return err
		}
		if err := f(inner); err != nil {
			return err
		}
		return g.turn.ends(inner)
	})
	if err != nil || !ran {
		return ran, err
	}
	g.held(time.Since(began))
	err = g.checkpoint()
	g.turn.leave(time.Now(), time.Since(began))
	return true, err
}

// rest closes the connections of a store that nothing used for a while. They have
// at least a MiB each, and the next use opens them again in about a millisecond.
func (g *gate) rest(now time.Time, after time.Duration) error {
	if g.used {
		g.used, g.restAt = false, now.Add(after)
	}
	if g.restAt.IsZero() || now.Before(g.restAt) {
		return nil
	}
	g.restAt = time.Time{}
	return g.Store.Rest()
}

// checkpoint runs after each transaction of the agent, so a long seal leaves
// a short log. When a reader keeps the pages in the log, the next try waits
// for as many new ones.
func (g *gate) checkpoint() error {
	g.used = true
	c, err := g.Store.Checkpoint(g.checkpointAt)
	if err != nil {
		return err
	}
	g.checkpointAt = checkpointPages
	if c.Blocked {
		if !g.checking {
			g.blocked++
		}
		g.checkpointAt += c.Pages - c.Done
	} else if c.Done == 0 && c.Pages >= checkpointPages {
		g.checkpointAt = c.Pages + checkpointPages // it did not run
	}
	return nil
}
