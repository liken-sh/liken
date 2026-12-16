package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// publishFullStatus writes the observations of a full pass. On a
// conflict, it merges and retries once for the same Machine.
//
// The cluster operator grants and reclaims reboot turns, and marks
// silent machines Lost. On conflict, read the Machine again. Keep the
// fresh RebootApproved condition exactly as the cluster operator wrote
// it, including the transition time it uses to detect stalled rollouts.
// Keep the fresh lists for any inventory the machine could not read.
// The machine reports its return by replacing a Lost phase.
//
// Ignore the inventory observation times. They can advance on
// every successful pass, and an older schema can prune them.
// If nothing else changed, skip the write. The heartbeat Lease shows
// that the machine is alive. A stale copy is safe because the watch
// delivers the newer object and starts another pass.
//
// A second conflict stays in the pass outcome for the retry timer.
// An annotation edit can win the write without waking the loop.
func publishFullStatus(r *reader, m *machine.Machine, status *machine.MachineStatus, inventory inventoryErrors) error {
	compare := *status
	compare.Hardware.InventoryTimes = m.Status.Hardware.InventoryTimes
	// The first upgraded pod can run before the API server has the
	// new Machine schema. If it pruned exactly this proof, send it
	// again with the next real change. Another writer clearing it
	// gives the Machine a new version and triggers a repair.
	if m.Status.FluxSyncTransfer == nil && compare.FluxSyncTransfer != nil &&
		r.fluxWritten != nil && *r.fluxWritten == *compare.FluxSyncTransfer &&
		r.ownStatusWrites().Wrote(m.Metadata.ResourceVersion) {
		compare.FluxSyncTransfer = nil
	}
	before, _ := json.Marshal(&m.Status)
	after, err := json.Marshal(&compare)
	if err == nil && bytes.Equal(before, after) {
		return nil
	}

	err = r.publishStatus(m, status)
	if !errors.Is(err, apiclient.ErrConflict) {
		return err
	}
	// freshMachine reads from the API server and not from the watch's
	// copy, because that copy can still lack the write that won.
	fresh, gerr := r.freshMachine(m.Metadata.Name)
	if gerr != nil || fresh.Metadata.UID != m.Metadata.UID {
		return err
	}
	status.Conditions = api.RemoveCondition(slices.Clone(status.Conditions), machine.RebootApprovedCondition)
	// The winning write sets the baseline for each transition time.
	// Keep this pass's order and omit conditions it no longer owns.
	now := time.Now()
	for i, c := range status.Conditions {
		if held := api.FindCondition(fresh.Status.Conditions, c.Type); held != nil && held.Status == c.Status {
			status.Conditions[i].LastTransitionTime = held.LastTransitionTime
		} else {
			status.Conditions[i].LastTransitionTime = now
		}
	}
	if grant := api.FindCondition(fresh.Status.Conditions, machine.RebootApprovedCondition); grant != nil {
		status.Conditions = append(status.Conditions, *grant)
	}
	inventory.retainFailed(&status.Hardware, fresh.Status.Hardware, r.inventory)
	return r.publishStatus(fresh, status)
}

// publishStatus posts transitions only after the final write succeeds.
// On a retry, compare with the fresh copy that the write replaced.
func (r *reader) publishStatus(m *machine.Machine, status *machine.MachineStatus) error {
	if _, err := r.writeStatus(m, status); err != nil {
		return err
	}
	postStatusEvents(machineEvents{r.recorder, machineReference(m)}, &m.Status, status)
	return nil
}
