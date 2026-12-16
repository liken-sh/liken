package main

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/profile"
)

// reportClock returns false when the machine needs a full pass.
// ClockSynchronized affects neither Ready nor phase. Only the clock
// record and its condition can change on this channel.
func reportClock(r *reader, m *machine.Machine, mm *machineMetrics) (bool, error) {
	if m.Status.ObservedGeneration != m.Metadata.Generation || m.Status.Phase == api.PhaseLost || granted(m) {
		return false, nil
	}
	// An older Machine schema can prune the Flux proof. Sending that
	// copy would forget the proof we sent and make the next backstop
	// look like a repair. Let a full pass check the slots again.
	if m.Status.FluxSyncTransfer == nil && r.fluxWritten != nil && r.fluxWritten.Protocol != "" {
		return false, nil
	}
	// Count facts once. An unreadable record sends us through the
	// full pass, which counts the work there.
	defer profile.Label("")
	profile.Label("facts")
	next, err := factsTree.ReadTimeStatus()
	if err != nil {
		return false, nil
	}

	mm.begin("facts")
	mm.begin("status")
	condition := clockCondition(next)
	condition.ObservedGeneration = m.Metadata.Generation
	if held := api.FindCondition(m.Status.Conditions, condition.Type); held != nil && next == m.Status.Time {
		condition.LastTransitionTime = held.LastTransitionTime
		if condition == *held {
			return true, nil
		}
	}

	status := m.Status
	status.Time = next
	status.Conditions = api.SetCondition(slices.Clone(status.Conditions), condition, time.Now())

	// If a grant or another edit won the write, the retry timer
	// starts a full pass. Never merge an old inventory into the
	// newer Machine.
	return true, r.publishStatus(m, &status)
}
