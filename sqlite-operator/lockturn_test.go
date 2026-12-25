package main

import (
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// counters is a transaction that only has the state.
type counters struct {
	replica.Tx
	state replica.State
}

func (c counters) State() (replica.State, error) { return c.state, nil }

func TestTheAgentLeavesTheLockToAProgram(t *testing.T) {
	t.Parallel()
	const held = 40 * time.Millisecond
	for _, tc := range []struct {
		name    string
		edits   int64 // of programs, since the last transaction of the agent
		backlog int64
		pause   time.Duration
	}{
		{"no program writes", 0, 0, 0},
		{"no program writes, and there is much to do", 0, 90_000, 0},
		{"a program writes", 1, 0, held},
		{"a program writes faster than the agent", 500, 100_000, held},
		{"the agent is behind", 500, 150_000, held / 2},
		{"the agent is far behind", 500, 200_000, 0},
		{"the agent is further behind", 500, 900_000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var turn turn
			before := replica.State{Seq: 1_000_000, SealedThrough: 1_000_000}
			after := replica.State{Seq: before.Seq + tc.edits, SealedThrough: before.Seq + tc.edits - tc.backlog}
			check(t, turn.begins(counters{state: before}))
			check(t, turn.ends(counters{state: before}))
			check(t, turn.begins(counters{state: after}))
			check(t, turn.ends(counters{state: after}))
			equal(t, turn.pause(held), tc.pause)
		})
	}
}
