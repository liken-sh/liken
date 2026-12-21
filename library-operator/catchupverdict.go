package main

// The verdict on whether a durable copy of a store has caught up with
// its peers (library-operator plan 103). The gap count alone cannot say:
// a copy records a gap only below the newest version it holds of a
// writer, so a copy that lacks a whole writer reads no gap. A copy that
// lacks a writer receives that writer's versions from any peer that
// holds them, so the verdict also asks that the copy has nearly stopped
// receiving changes by sync. The catchup container and the wait of a
// Job both run this type over readings of one agent.

import "time"

// How often the catchup container and a Job's wait read the agent. Sync
// runs on a backoff with a cap well above this, so a reading this often
// sees each sync.
const catchupReadInterval = 5 * time.Second

// copyState names where a copy stands. The name is what the probe's line,
// the log line, and the gauge's label carry.
type copyState string

const (
	stateNoHandshake      copyState = "NoHandshake"
	stateNoMembers        copyState = "NoMembers"
	stateReceiving        copyState = "Receiving"
	stateBehind           copyState = "Behind"
	stateCaughtUp         copyState = "CaughtUp"
	stateGapsNoPeerHolds  copyState = "GapsNoPeerHolds"
	stateNotQuiet         copyState = "NotQuiet"
	stateAgentUnreachable copyState = "AgentUnreachable"
)

// copyStates lists every state, so the gauge exports a series for each.
var copyStates = []copyState{
	stateNoHandshake, stateNoMembers, stateReceiving, stateBehind, stateCaughtUp,
	stateGapsNoPeerHolds, stateNotQuiet, stateAgentUnreachable,
}

// ready reports whether the state lets the copy count as ready.
// GapsNoPeerHolds and NotQuiet are ready because waiting longer cannot
// help: no peer offers the missing versions, or the readings never
// settle and a copy must not stay not ready for ever on them.
func (s copyState) ready() bool {
	return s == stateCaughtUp || s == stateGapsNoPeerHolds || s == stateNotQuiet
}

// agentReading is one reading of an agent. A counter is a float because
// Prometheus serves every sample as one. err is set when the agent's
// metrics or its API did not answer, and the other fields are then zero.
type agentReading struct {
	at          time.Time
	handshakes  float64
	syncChanges float64
	queue       int64
	gaps        int64
	// unapplied counts the versions the agent received in full and has
	// not applied, whose rows its copy does not hold yet.
	unapplied int64
	// members counts the Alive members of the cluster. With none, the
	// gap count reads no writer at all and says nothing.
	members int64
	err     error
}

// complete reports whether the copy holds what its peers sent, within the
// limits. No unapplied version is allowed, because one version can hold
// the rows of hundreds of files. A copy at rest has none, unless the agent
// failed to apply one. The agent tries that version again after 5 minutes,
// and then at longer waits (partial_retries in corrosion/config.toml). It
// also tries again when it restarts, as it does in the retry of a Job.
func (r agentReading) complete(maxGaps, maxQueue int64) bool {
	return r.gaps <= maxGaps && r.queue <= maxQueue && r.unapplied == 0
}

// catchupThresholds are the limits the operator writes into the catchup
// container's arguments.
type catchupThresholds struct {
	maxGaps      int64
	maxQueue     int64
	quietChanges float64
	noPeerWait   time.Duration
	ceiling      time.Duration
}

// catchupVerdict keeps what the verdict needs from earlier readings of
// one agent's life.
type catchupVerdict struct {
	limits catchupThresholds

	// started is the first reading of this agent's life, which stands in
	// for the agent's start, and handshake is the first reading with a
	// completed handshake.
	started   time.Time
	handshake time.Time
	// recent holds the readings of the last minute and the one before
	// them, so the change of the sync counter over the last full minute
	// is the newest reading less the oldest.
	recent []agentReading
	// quietBehind is the first reading of the run of quiet readings with
	// more gaps than the limit, and is zero outside such a run.
	quietBehind time.Time
	// noPeer is the gap count the copy entered GapsNoPeerHolds with, and
	// is negative outside that state.
	noPeer int64
	// readyOnce is set once the copy was caught up in this agent's life,
	// and over counts the readings in a row over the gap limit since.
	readyOnce bool
	over      int
	// spell is the first reading of the current run of readings judged
	// not ready, and is zero while the copy is judged ready. The ceiling
	// counts from it, so a copy that has lived for hours still turns not
	// ready when it falls behind.
	spell time.Time
	// state is the state the last reading gave.
	state copyState
}

func newCatchupVerdict(limits catchupThresholds) *catchupVerdict {
	return &catchupVerdict{limits: limits, noPeer: -1}
}

// restart forgets the agent's earlier life, from the reading given.
func (v *catchupVerdict) restart(at time.Time) {
	*v = catchupVerdict{limits: v.limits, noPeer: -1, started: at, spell: at}
}

// observe takes one reading and returns the state it gives.
func (v *catchupVerdict) observe(reading agentReading) copyState {
	// An agent that does not answer has no ceiling, because the agent's
	// own liveness probe restarts it, and a copy whose agent is down
	// serves nothing.
	if reading.err != nil {
		if v.started.IsZero() {
			v.started = reading.at
		}
		v.state = v.ceilinged(reading.at, stateAgentUnreachable)
		return v.state
	}
	// A counter that falls belongs to an agent that started again, with
	// whatever it held on its volume, so the verdict starts again.
	if v.started.IsZero() || v.fell(reading) {
		v.restart(reading.at)
	}
	if v.handshake.IsZero() && reading.handshakes > 0 {
		v.handshake = reading.at
	}
	v.remember(reading)
	v.state = v.ceilinged(reading.at, v.judge(reading))
	return v.state
}

// fell reports whether either counter fell since the last reading, which
// only an agent that started again does.
func (v *catchupVerdict) fell(reading agentReading) bool {
	if len(v.recent) == 0 {
		return false
	}
	last := v.recent[len(v.recent)-1]
	return reading.handshakes < last.handshakes || reading.syncChanges < last.syncChanges
}

// remember keeps the reading, and drops each reading that a reading at
// least a minute old makes unneeded for the last full minute.
func (v *catchupVerdict) remember(reading agentReading) {
	v.recent = append(v.recent, reading)
	for len(v.recent) > 1 && reading.at.Sub(v.recent[1].at) >= time.Minute {
		v.recent = v.recent[1:]
	}
}

// quiet reports whether the copy received fewer changes by sync than the
// limit over the last full minute. The minute counts from the first
// handshake, because the handshake completes before the changes of that
// sync arrive, and a minute before it says nothing about the peers.
func (v *catchupVerdict) quiet(reading agentReading) bool {
	oldest := v.recent[0]
	if reading.at.Sub(oldest.at) < time.Minute || reading.at.Sub(v.handshake) < time.Minute {
		return false
	}
	return reading.syncChanges-oldest.syncChanges < v.limits.quietChanges
}

// judge gives the state of one reading before the ceiling applies.
func (v *catchupVerdict) judge(reading agentReading) copyState {
	if reading.handshakes == 0 {
		return stateNoHandshake
	}
	if reading.members == 0 {
		return stateNoMembers
	}
	// A walk sends changes by sync for as long as it writes, so a copy
	// that was caught up once needs no quiet to stay ready. Only a gap
	// count over the limit on several readings in a row turns it back.
	if v.readyOnce {
		if reading.gaps <= v.limits.maxGaps {
			v.over = 0
			return stateCaughtUp
		}
		v.over++
		if v.over < 3 {
			return stateCaughtUp
		}
		return stateBehind
	}
	quiet := v.quiet(reading)
	if v.noPeer >= 0 {
		if reading.gaps <= v.noPeer {
			return v.noPeerOrCaughtUp(reading, quiet)
		}
		// More gaps than the copy entered with are versions some peer
		// sends, so the wait for them starts again.
		v.noPeer = -1
		v.quietBehind = time.Time{}
	}
	if !quiet {
		v.quietBehind = time.Time{}
		return stateReceiving
	}
	if reading.complete(v.limits.maxGaps, v.limits.maxQueue) {
		v.readyOnce = true
		v.quietBehind = time.Time{}
		return stateCaughtUp
	}
	// The wait for gaps no peer holds counts only while nothing else keeps
	// the copy behind, because that wait ends in a ready state.
	if reading.gaps <= v.limits.maxGaps || reading.unapplied > 0 {
		v.quietBehind = time.Time{}
		return stateBehind
	}
	// A copy that stays quiet while it lacks versions lacks versions that
	// no peer holds, because a client asks only for what a peer offers.
	if v.quietBehind.IsZero() {
		v.quietBehind = reading.at
	}
	if reading.at.Sub(v.quietBehind) >= v.limits.noPeerWait {
		v.noPeer = reading.gaps
		return stateGapsNoPeerHolds
	}
	return stateBehind
}

// noPeerOrCaughtUp keeps a copy in GapsNoPeerHolds until it is caught up
// by the ordinary rule.
func (v *catchupVerdict) noPeerOrCaughtUp(reading agentReading, quiet bool) copyState {
	if quiet && reading.complete(v.limits.maxGaps, v.limits.maxQueue) {
		v.noPeer = -1
		v.readyOnce = true
		return stateCaughtUp
	}
	return stateGapsNoPeerHolds
}

// ceilinged turns a state that is not ready into NotQuiet once the
// ceiling has passed since the spell of not-ready readings began, so no
// copy stays not ready for ever on a misjudged reading. In the agent's
// first spell, a handshake state counts from the first handshake, and
// NoHandshake and AgentUnreachable count from the agent's start.
func (v *catchupVerdict) ceilinged(at time.Time, state copyState) copyState {
	if state.ready() {
		v.spell = time.Time{}
		return state
	}
	if v.spell.IsZero() {
		v.spell = at
	}
	from := v.spell
	if state != stateNoHandshake && state != stateAgentUnreachable && v.handshake.After(from) {
		from = v.handshake
	}
	if at.Sub(from) >= v.limits.ceiling {
		return stateNotQuiet
	}
	return state
}
