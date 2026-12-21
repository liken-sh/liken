package main

import (
	"errors"
	"testing"
	"time"
)

// The thresholds every verdict test runs with: the operator's own.
func testThresholds() catchupThresholds {
	return catchupThresholds{
		maxGaps:      catchupMaxGaps,
		maxQueue:     catchupMaxQueue,
		quietChanges: catchupQuietChanges,
		noPeerWait:   catchupNoPeerWait,
		ceiling:      catchupCeiling,
	}
}

// readingRun builds the readings of one agent, one every five seconds
// from the start of its life, the cadence of the catchup role.
type readingRun struct {
	start    time.Time
	readings []agentReading
	// members is the count of Alive members each reading reads, and
	// unapplied the count of versions received and not applied.
	members   int64
	unapplied int64
}

func newReadingRun() *readingRun {
	return &readingRun{start: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), members: 1}
}

// withMembers sets the count of Alive members the readings after it read.
func (r *readingRun) withMembers(members int64) *readingRun {
	r.members = members
	return r
}

// withUnapplied sets the count of versions received and not applied that
// the readings after it read.
func (r *readingRun) withUnapplied(versions int64) *readingRun {
	r.unapplied = versions
	return r
}

// next is the time of the reading after the last one.
func (r *readingRun) next() time.Time {
	return r.start.Add(time.Duration(len(r.readings)) * catchupReadInterval)
}

// last is the newest reading, or a reading of nothing before the first.
func (r *readingRun) last() agentReading {
	if len(r.readings) == 0 {
		return agentReading{}
	}
	return r.readings[len(r.readings)-1]
}

// hold adds readings for the duration given, each with the same
// handshakes, gaps, and queue, and a sync counter that rises at the rate
// given per minute. The counter rises once a minute by the whole rate,
// so each full minute of readings holds exactly one rise.
func (r *readingRun) hold(duration time.Duration, handshakes float64, perMinute float64, gaps, queue int64) *readingRun {
	perReadingsMinute := int(time.Minute / catchupReadInterval)
	for range int(duration / catchupReadInterval) {
		changes := r.last().syncChanges
		if len(r.readings)%perReadingsMinute == 0 {
			changes += perMinute
		}
		reading := agentReading{
			at:          r.next(),
			handshakes:  handshakes,
			syncChanges: changes,
			gaps:        gaps,
			queue:       queue,
			members:     r.members,
			unapplied:   r.unapplied,
		}
		r.readings = append(r.readings, reading)
	}
	return r
}

// unreachable adds one reading of an agent that does not answer.
func (r *readingRun) unreachable() *readingRun {
	r.readings = append(r.readings, agentReading{at: r.next(), err: errors.New("connection refused")})
	return r
}

// unreachableFor adds readings of an agent that does not answer, for the
// duration given.
func (r *readingRun) unreachableFor(duration time.Duration) *readingRun {
	for range int(duration / catchupReadInterval) {
		r.unreachable()
	}
	return r
}

// verdict feeds every reading to a new verdict and returns the last state.
func (r *readingRun) verdict() copyState {
	verdict := newCatchupVerdict(testThresholds())
	state := copyState("")
	for _, reading := range r.readings {
		state = verdict.observe(reading)
	}
	return state
}

// Each case is a series of readings of one agent and the state the
// verdict reaches on the last of them.
func TestTheVerdictFollowsTheReadingsOfOneAgent(t *testing.T) {
	cases := []struct {
		name  string
		run   *readingRun
		want  copyState
		ready bool
	}{
		{
			name: "an agent with no handshake",
			run:  newReadingRun().hold(2*time.Minute, 0, 0, 0, 0),
			want: stateNoHandshake,
		},
		{
			name:  "a quiet minute below the threshold",
			run:   newReadingRun().hold(2*time.Minute, 1, catchupQuietChanges-1, 0, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "a minute at the threshold",
			run:  newReadingRun().hold(2*time.Minute, 1, catchupQuietChanges, 0, 0),
			want: stateReceiving,
		},
		{
			name: "a copy younger than a full minute",
			run:  newReadingRun().hold(30*time.Second, 1, 0, 0, 0),
			want: stateReceiving,
		},
		{
			name:  "gaps at the limit",
			run:   newReadingRun().hold(2*time.Minute, 1, 0, catchupMaxGaps, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "gaps over the limit",
			run:  newReadingRun().hold(2*time.Minute, 1, 0, catchupMaxGaps+1, 0),
			want: stateBehind,
		},
		{
			name: "a queue over the limit",
			run:  newReadingRun().hold(2*time.Minute, 1, 0, 0, catchupMaxQueue+1),
			want: stateBehind,
		},
		{
			name: "a version received and not applied",
			run:  newReadingRun().withUnapplied(1).hold(2*time.Minute, 1, 0, 0, 0),
			want: stateBehind,
		},
		{
			name:  "the last received version applied",
			run:   newReadingRun().withUnapplied(1).hold(2*time.Minute, 1, 0, 0, 0).withUnapplied(0).hold(catchupReadInterval, 1, 0, 0, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "gaps past the wait while received versions are not applied",
			run:  newReadingRun().withUnapplied(1).hold(catchupNoPeerWait+2*time.Minute, 1, 0, catchupMaxGaps+1, 0),
			want: stateBehind,
		},
		{
			name: "gaps no peer holds end in caught up only when what arrived is applied",
			run: newReadingRun().hold(catchupNoPeerWait+2*time.Minute, 1, 0, 6, 0).
				withUnapplied(1).hold(catchupReadInterval, 1, 0, 0, 0),
			want:  stateGapsNoPeerHolds,
			ready: true,
		},
		{
			name: "a copy ready once stays ready while it applies what a walk sent",
			run: newReadingRun().hold(2*time.Minute, 1, 0, 0, 0).
				withUnapplied(3).hold(time.Minute, 1, 10*catchupQuietChanges, 0, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "quiet with gaps for less than the wait",
			run:  newReadingRun().hold(catchupNoPeerWait, 1, 0, 6, 0),
			want: stateBehind,
		},
		{
			name:  "quiet with gaps past the wait",
			run:   newReadingRun().hold(catchupNoPeerWait+2*time.Minute, 1, 0, 6, 0),
			want:  stateGapsNoPeerHolds,
			ready: true,
		},
		{
			name:  "gaps no peer holds stay at the count they entered with",
			run:   newReadingRun().hold(catchupNoPeerWait+2*time.Minute, 1, 0, 6, 0).hold(time.Minute, 1, catchupQuietChanges*2, 6, 0),
			want:  stateGapsNoPeerHolds,
			ready: true,
		},
		{
			name: "gaps no peer holds end in caught up when the gaps fill",
			run: newReadingRun().hold(catchupNoPeerWait+2*time.Minute, 1, 0, 6, 0).
				hold(catchupReadInterval, 1, 0, catchupMaxGaps, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "gaps no peer holds end when the count rises",
			run:  newReadingRun().hold(catchupNoPeerWait+2*time.Minute, 1, 0, 6, 0).hold(catchupReadInterval, 1, 0, 7, 0),
			want: stateBehind,
		},
		{
			name: "receiving until the ceiling",
			run:  newReadingRun().hold(catchupCeiling-catchupReadInterval, 1, 10*catchupQuietChanges, 1000, 0),
			want: stateReceiving,
		},
		{
			name:  "receiving past the ceiling",
			run:   newReadingRun().hold(catchupCeiling+catchupReadInterval, 1, 10*catchupQuietChanges, 1000, 0),
			want:  stateNotQuiet,
			ready: true,
		},
		{
			name:  "no handshake past the ceiling from the agent's start",
			run:   newReadingRun().hold(catchupCeiling+catchupReadInterval, 0, 0, 0, 0),
			want:  stateNotQuiet,
			ready: true,
		},
		{
			name: "the ceiling counts from the first handshake",
			run: newReadingRun().hold(10*time.Minute, 0, 0, 0, 0).
				hold(catchupCeiling-time.Minute, 1, 10*catchupQuietChanges, 1000, 0),
			want: stateReceiving,
		},
		{
			name: "a copy ready once is ready at the gap limit while changes arrive",
			run: newReadingRun().hold(2*time.Minute, 1, 0, 0, 0).
				hold(time.Minute, 1, 10*catchupQuietChanges, catchupMaxGaps, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "a copy ready once stays ready over two readings over the limit",
			run: newReadingRun().hold(2*time.Minute, 1, 0, 0, 0).
				hold(2*catchupReadInterval, 1, 0, catchupMaxGaps+1, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "a copy ready once turns behind on three readings over the limit",
			run: newReadingRun().hold(2*time.Minute, 1, 0, 0, 0).
				hold(3*catchupReadInterval, 1, 0, catchupMaxGaps+1, 0),
			want: stateBehind,
		},
		{
			name: "a falling handshake counter starts the verdict again",
			run: newReadingRun().hold(2*time.Minute, 5, 0, 0, 0).
				hold(catchupReadInterval, 1, 0, 0, 0),
			want: stateReceiving,
		},
		{
			name: "an agent that does not answer",
			run:  newReadingRun().hold(2*time.Minute, 1, 0, 0, 0).unreachable(),
			want: stateAgentUnreachable,
		},
		{
			name:  "an agent that does not answer past the ceiling",
			run:   newReadingRun().hold(catchupCeiling+time.Minute, 0, 0, 0, 0).unreachable(),
			want:  stateNotQuiet,
			ready: true,
		},
		{
			name: "an agent that stops answering after it caught up",
			run:  newReadingRun().hold(2*time.Hour, 1, 0, 0, 0).unreachable(),
			want: stateAgentUnreachable,
		},
		{
			// The ceiling bounds how long an agent that stops answering
			// holds its pod unhealthy, and so how long the store's
			// IfHealthyBudget can keep a drain from taking a ready copy.
			name:  "an agent that stops answering for the ceiling",
			run:   newReadingRun().hold(2*time.Hour, 1, 0, 0, 0).unreachableFor(catchupCeiling + time.Minute),
			want:  stateNotQuiet,
			ready: true,
		},
		{
			name: "an agent that stops answering for less than the ceiling",
			run:  newReadingRun().hold(2*time.Hour, 1, 0, 0, 0).unreachableFor(catchupCeiling - time.Minute),
			want: stateAgentUnreachable,
		},
		{
			name: "a copy two hours old that falls behind",
			run: newReadingRun().hold(2*time.Hour, 1, 0, 0, 0).
				hold(10*time.Minute, 1, 0, catchupMaxGaps+1, 0),
			want: stateBehind,
		},
		{
			name: "a copy that falls behind past the ceiling of that spell",
			run: newReadingRun().hold(2*time.Hour, 1, 0, 0, 0).
				hold(catchupCeiling+time.Minute, 1, 0, catchupMaxGaps+1, 0),
			want:  stateNotQuiet,
			ready: true,
		},
		{
			name: "a members table with no Alive row",
			run:  newReadingRun().withMembers(0).hold(2*time.Minute, 1, 0, 0, 0),
			want: stateNoMembers,
		},
		{
			name:  "the first write of the members table",
			run:   newReadingRun().withMembers(0).hold(time.Minute, 1, 0, 0, 0).withMembers(3).hold(time.Minute, 1, 0, 0, 0),
			want:  stateCaughtUp,
			ready: true,
		},
		{
			name: "a falling sync counter starts the verdict again",
			run: newReadingRun().hold(2*time.Minute, 1, catchupQuietChanges-1, 0, 0).
				hold(catchupReadInterval, 1, -10*catchupQuietChanges, 0, 0),
			want: stateReceiving,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			state := testCase.run.verdict()
			if state != testCase.want {
				t.Errorf("state = %s, want %s", state, testCase.want)
			}
			if state.ready() != testCase.ready {
				t.Errorf("%s reads ready = %v, want %v", state, state.ready(), testCase.ready)
			}
		})
	}
}
