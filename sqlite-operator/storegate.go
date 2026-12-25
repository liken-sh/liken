package main

import (
	"context"
	"errors"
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
	// limits say when the log is too long. While it is, emptyAt is when the next try is
	// due, emptyPause after a failed one, and emptying is the try that runs.
	limits     store.LogLimits
	emptyAt    time.Time
	emptyPause time.Duration
	emptying   chan emptied
	stopEmpty  context.CancelFunc
	blocked    int64 // checkpoints that a reader held up
	checking   bool  // the reader can be the check of the indexes
	held       func(time.Duration)
	used       bool      // whether the connections can be open since the last rest
	restAt     time.Time // when they close, zero while they are closed
	turn       turn
}

// checkpointPages is under the 1,000 at which SQLite makes a program move the
// log in its own commit, with two syncs.
const checkpointPages = 500

// logLimits have a size that is far over what the log has when its pages move out in time.
var logLimits = store.LogLimits{Size: 64 << 20, Large: 512 << 20, Wait: 200 * time.Millisecond, MostWait: 2 * time.Second}

const (
	// The pause after a try that failed doubles from the first to the longest one, so the
	// programs lose little time beside a reader that stays.
	firstEmptyPause   = time.Second
	longestEmptyPause = 10 * time.Second
	// quietEmptyPause comes on top for a copy that got quiet while a program still used its
	// log. SQLite tells nobody that a reader ended, and with no commit there is no other
	// event.
	quietEmptyPause = time.Minute
	// emptyShare is how many times as long as the last wait the programs then have without
	// one, when the log was so large that the wait could be long.
	emptyShare = 10
)

// emptied is the result of one try to empty the log.
type emptied struct {
	store.Emptied
	took time.Duration
	err  error
}

func newGate(s *store.Store, held func(time.Duration)) *gate {
	return &gate{Store: s, checkpointAt: checkpointPages, limits: logLimits, held: held, used: true}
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
	return errors.Join(g.emptyLog(now), g.Store.Rest())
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
	return g.emptyLog(time.Now())
}

// emptyLog is for a log that a checkpoint alone does not keep short, because programs
// read all the time. It starts a try beside the loop of the copy, because the syncs and the
// waits can take seconds. The check of the indexes reads for longer than any try waits.
func (g *gate) emptyLog(now time.Time) error {
	if g.checking || g.emptying != nil || now.Before(g.emptyAt) {
		return nil
	}
	g.emptyAt = time.Time{}
	size, err := g.Store.LogSize()
	if err != nil || size <= g.limits.Size {
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan emptied, 1)
	g.emptying, g.stopEmpty = done, stop
	go func() {
		start := time.Now()
		e, err := g.Store.EmptyLog(ctx, g.limits)
		done <- emptied{e, time.Since(start), err}
	}()
	return nil
}

// emptyDue is when the loop has to call emptyLog again, or zero.
func (g *gate) emptyDue() time.Time {
	switch {
	case g.checking || g.emptying != nil || g.emptyAt.IsZero():
		return time.Time{}
	case !g.used && g.restAt.IsZero():
		return g.emptyAt.Add(quietEmptyPause) // A commit of a program calls it earlier.
	}
	return g.emptyAt
}

// emptied takes the result of a try.
func (g *gate) emptied(e emptied) {
	g.stopEmpty()
	g.emptying = nil
	if e.Held > 0 {
		g.held(e.Held)
	}
	if e.Done {
		g.emptyPause = 0
	} else {
		g.emptyPause = min(max(firstEmptyPause, 2*g.emptyPause), longestEmptyPause)
	}
	// A try that took long had a slow disk, and the programs need it too.
	pause := max(g.emptyPause, e.took)
	if e.Size > g.limits.Large {
		pause = max(pause, emptyShare*e.Held)
	}
	g.emptyAt = time.Now().Add(pause)
}

// Close waits for the try that runs, because its connection has the files open.
func (g *gate) Close() error {
	if g.emptying != nil {
		g.stopEmpty()
		<-g.emptying // The next open repairs what it found.
	}
	return g.Store.Close()
}
