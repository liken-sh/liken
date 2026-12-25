package main

import (
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// turn gives the programs their share of the write lock. A program that finds the lock
// taken sleeps, up to 100 ms at the end, and asks again. SQLite tells nobody that it waits.
// The agent can write for seconds without a pause, for one seal or merge after another, and
// a program would find the lock taken nearly each time. So after a transaction, the agent
// leaves the lock free for as long as it had it, when a program committed just before. A
// program that writes a lot gets half of the time. One that writes a little costs one pause
// for each commit.
type turn struct {
	seq     int64 // the change counter after the last transaction of the agent
	backlog int64 // how many edits had no checksum then
	commits bool  // whether a program committed before that transaction
	until   time.Time
}

// leavesTheLock turns the pause on. It is off: a program that writes a lot then gets ahead of
// the agent, and the edits of all programs become durable later.
const leavesTheLock = false

// With more edits than fullPause that have no checksum, the pause gets shorter, and with
// noPause there is none. Otherwise a program that never stops would write faster than the
// agent can send, and its edits would be on this node only for longer and longer.
const (
	fullPause = 100_000
	noPause   = 200_000
)

// begins and ends run in the transaction, so no commit is missed.
func (t *turn) begins(tx replica.Tx) error {
	state, err := tx.State()
	t.commits = t.seq != 0 && state.Seq != t.seq
	return err
}

func (t *turn) ends(tx replica.Tx) error {
	state, err := tx.State()
	t.seq, t.backlog = state.Seq, state.Seq-state.SealedThrough
	return err
}

func (t *turn) leave(now time.Time, held time.Duration) {
	t.until = time.Time{}
	if leavesTheLock {
		t.until = now.Add(t.pause(held))
	}
}

func (t *turn) pause(held time.Duration) time.Duration {
	if !t.commits {
		return 0
	}
	share := float64(noPause-t.backlog) / (noPause - fullPause)
	return time.Duration(float64(held) * min(1, max(0, share)))
}
