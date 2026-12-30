package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

type leaderTurns struct {
	members             map[string]bool
	cleaning, unclaimed []string
	reserved            int
}

// Removing a leader from the spec leaves its etcd vote in place.
// After it boots as a follower, let it clean up its old Node before
// the next leader takes a turn.
func (l *leaderTurns) observe(m *machine.Machine, desired []string) bool {
	name := m.Metadata.Name
	current := api.FindCondition(m.Status.Conditions, "NodeCurrent")
	departing := current != nil && current.Status != api.ConditionTrue
	if departing {
		l.cleaning = append(l.cleaning, name)
	}
	l.members[name] = slices.Contains(desired, name) || m.Status.Role == api.RoleLeader || departing
	return l.members[name]
}

func (l leaderTurns) blockedByCleanup(name string) bool {
	return len(l.cleaning) > 0 && !slices.Contains(l.cleaning, name)
}

// A previous controller can have recorded turns for two leaders
// before it knew one was leaving. Reclaim conflicting turns while
// the machines are available. A claim races the reclaim at the same
// resourceVersion. If the claim wins, the next pass sees Updating
// and leaves that grant alone.
func (l leaderTurns) check(r *rollout, leaderUnheard bool) {
	conflicts := func(name string) bool { return l.reserved > 1 || l.blockedByCleanup(name) }
	for _, name := range l.unclaimed {
		if conflicts(name) {
			r.revoke = append(r.revoke, name)
			r.waits[name] = "Removed the unclaimed reboot grant to keep one leader out of service at a time"
		}
	}
	r.confirm = slices.DeleteFunc(r.confirm, func(name string) bool {
		if !l.members[name] {
			return false
		}
		if conflicts(name) {
			r.revoke = append(r.revoke, name)
			return true
		}
		return leaderUnheard
	})
}

const deferredTurn = "RebootTurnDeferred"

// Merely skipping a confirmation keeps the pending entry at its
// original resourceVersion. It can block cleanup forever, and the
// original writer can still grant it. A condition separate from
// RebootApproved advances the version without granting a turn. Naming
// the version makes the write change status even on a second deferral.
// The machine operator drops this condition on its next pass.
func reclaimTurn(reads *fleetReader, m *machine.Machine, message string, now time.Time) {
	status := m.Status
	status.Conditions = slices.Clone(status.Conditions)
	if api.FindCondition(status.Conditions, machine.RebootApprovedCondition) == nil {
		message = fmt.Sprintf("Deferred the turn at Machine resourceVersion %s to keep one leader out of service at a time", m.Metadata.ResourceVersion)
		status.Conditions = api.SetCondition(status.Conditions, api.Condition{
			Type: deferredTurn, Status: api.ConditionTrue, Reason: reasonRebootTurnReclaimed,
			ObservedGeneration: m.Metadata.Generation, Message: message,
		}, now)
	} else {
		status.Conditions = api.RemoveCondition(status.Conditions, machine.RebootApprovedCondition)
		if message == "" {
			message = "Removed the reboot turn grant, because the machine is available and requests no reboot"
		}
	}
	if err := reads.publishStatus(m, &status); err != nil {
		reads.failedf("reclaiming the reboot turn of Machine %s: %w", m.Metadata.Name, err)
		return
	}
	reads.recorder.Normal(machineReference(m), reasonRebootTurnReclaimed, message)
}
