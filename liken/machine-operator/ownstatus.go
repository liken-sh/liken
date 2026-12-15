package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// publishOwnStatus writes the status that this pass observed, and
// when the write conflicts it merges and retries once.
//
// The cluster operator grants and reclaims reboot turns, and marks
// silent machines Lost. On conflict, read the Machine again. Keep the
// fresh RebootApproved condition exactly as the cluster operator wrote
// it, including the transition time it uses to detect stalled rollouts.
// Keep the fresh lists for any inventory the machine could not read.
// The machine reports its return by replacing a Lost phase.
//
// before is the previous status marshaled to JSON. Compare it with
// the new status, ignoring the observation times. A successful check
// can advance them on every pass, and an older schema can prune them.
// If nothing else changed, skip the write. The heartbeat Lease shows
// that the machine is alive. A stale copy is safe because the watch
// delivers the newer object and starts another pass.
//
// A second conflict is not retried, because the write that won is
// already queued on the watch and triggers the pass that publishes.
func publishOwnStatus(r *reader, m *machine.Machine, status *machine.MachineStatus, before []byte, inventory inventoryErrors) error {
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
	if gerr != nil {
		return err
	}
	status.Conditions = api.RemoveCondition(slices.Clone(status.Conditions), machine.RebootApprovedCondition)
	if grant := api.FindCondition(fresh.Status.Conditions, machine.RebootApprovedCondition); grant != nil {
		status.Conditions = append(status.Conditions, *grant)
	}
	inventory.retainFailed(&status.Hardware, fresh.Status.Hardware, r.inventory)
	return r.publishStatus(fresh, status)
}
