package main

import (
	"errors"
	"fmt"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// A restored Cluster can lack the transfer even after a machine has
// retired its file. A single surviving guard still rules out a release
// that could recreate the file. An unreadable guard does too.
func needsFluxProtocol(live *cluster.Cluster) bool {
	s := live.Status.FluxSyncTransfer
	if live.Spec.FluxSyncTransfer != nil || s.ApprovedID != "" || s.ActiveID != "" || s.AdoptedID != "" {
		return true
	}
	return localFluxRetirement()
}

func localFluxRetirement() bool {
	for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
		if id, err := machine.ReadFluxRetirement(dir); err != nil || id != "" {
			return true
		}
	}
	ack, err := factsTree.ReadFluxSyncTransfer()
	return err != nil || ack != nil
}

// A staged record can survive an operator restart or loss of the
// release server. Check the slot before a reboot can consume the record.
func checkFluxTrial(staged []byte) error {
	record, err := machine.ParseSystemRelease(staged)
	if err != nil {
		return errors.New("the staged system release cannot be read")
	}
	r, digest, err := machine.ReadFluxSlot(systemSlotDir(record.Slot))
	if err != nil || digest != record.ReleaseDigest || r.Metadata.Name != record.Version {
		return fmt.Errorf("slot %s cannot prove support for Flux sync transfer in the staged release. Choose a compatible release", record.Slot)
	}
	return nil
}

// A reboot after the first artifact write would apply the staged
// transfer with an incomplete fallback. Once init has committed the
// decision it can recover without two complete releases.
func waitForFluxWithdrawal(c document, live *cluster.Cluster, facts *machine.MachineStatus, running runningCluster) bool {
	return live.Spec.FluxSyncTransfer != nil && (running.doc == nil || running.doc.Spec.FluxSyncTransfer == nil) &&
		facts != nil && live.Spec.Version != "" && live.Spec.Version != facts.Version.Liken &&
		(c.err != nil || c.before != "")
}
