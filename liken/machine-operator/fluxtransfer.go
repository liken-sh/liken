package main

import (
	"fmt"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

func fluxSyncProof(live *cluster.Cluster, facts *machine.MachineStatus, f *fetcher) *machine.FluxSyncTransferStatus {
	f.trackFluxPayload(live != nil && live.Spec.FluxSyncTransfer != nil)
	if live == nil || (live.Spec.FluxSyncTransfer == nil && !live.FeatureEnabled(cluster.FeatureFlux)) {
		return nil
	}
	s := &machine.FluxSyncTransferStatus{Protocol: machine.FluxSyncProtocol}
	if facts == nil {
		s.Problem = "The boot facts are unavailable"
		return s
	}
	s.BootID = machine.BootID(facts.Boot)
	s.Problem = checkFluxSlots(s, live, facts, f)
	return s
}

func checkFluxSlots(s *machine.FluxSyncTransferStatus, live *cluster.Cluster, facts *machine.MachineStatus, f *fetcher) string {
	if s.BootID == "" {
		return "The boot ID is missing"
	}
	if facts.Storage.MachineState.Backing != machine.BackingPartition ||
		facts.Storage.SystemA.Backing != machine.BackingPartition ||
		facts.Storage.SystemB.Backing != machine.BackingPartition {
		return "Flux sync transfer needs machineState and both system slots on disk"
	}
	// A compatible rollback can change the target while this boot still
	// runs without a local seed. Keep that acknowledgement independent
	// of the checks that decide whether a new transfer may proceed.
	if problem := checkFluxAck(s, live); problem != "" {
		return problem
	}
	if f.writingSlot() || (live.Spec.Version != "" && live.Spec.Version != facts.Version.Liken) {
		return "Wait for the release download and upgrade to finish"
	}
	store := machine.SystemReleases(stateDir)
	if stage, err := store.LoadStaged(); err != nil || stage != nil {
		return "Check the staged system release and finish its trial"
	}
	if attempted, err := store.LoadAttempted(); err != nil || attempted != "" {
		return "Check the pending system release trial or return to the proven slot"
	}
	raw, err := store.LoadProven()
	if err != nil {
		return "The proven system release cannot be read"
	}
	proven, err := machine.ParseSystemRelease(raw)
	if err != nil || proven.Slot != facts.Boot.Slot || proven.Version != facts.Version.Liken {
		return "Boot the slot and version in the proven system release"
	}
	var slots [2]fluxSlot
	for i, slot := range []string{"A", "B"} {
		dir := systemSlotDir(slot)
		release, digest, err := machine.ReadFluxSlot(dir)
		slots[i] = fluxSlot{name: slot, dir: dir, release: release}
		if err != nil {
			return fmt.Sprintf("Check slot %s for a complete release.yaml that supports Flux sync transfer", slot)
		}
		if slot == "A" {
			s.SlotA = digest
		} else {
			s.SlotB = digest
		}
		entry := live.Spec.Releases.Entry(release.Metadata.Name)
		if entry == nil || entry.Digest != digest {
			return fmt.Sprintf("The release in slot %s does not match the Cluster catalog", slot)
		}
		if slot == proven.Slot && (release.Metadata.Name != proven.Version || (proven.ReleaseDigest != "" && digest != proven.ReleaseDigest)) {
			return fmt.Sprintf("The release in running slot %s differs from its proven record", slot)
		}
	}
	request := live.Spec.FluxSyncTransfer
	if request == nil {
		return ""
	}
	if err := request.Validate(); err != nil {
		return "Check the Flux sync transfer request"
	}
	status := live.Status.FluxSyncTransfer
	if status.AdoptedID == request.ID && status.Consistent(request.ID) && s.RetiredID == request.ID {
		// The transfer is complete here. Running a new operator pod
		// must not read both system images again on a retired host.
		f.trackFluxPayload(false)
		return ""
	}
	if problem := f.checkFluxPayload(request.ID, s, slots); problem != "" {
		return problem
	}
	s.CheckedID = request.ID
	return ""
}

// A prior boot's acknowledgement or a surviving slot marker alone
// cannot establish that k3s started without the local sync file.
func checkFluxAck(s *machine.FluxSyncTransferStatus, live *cluster.Cluster) string {
	ack, err := factsTree.ReadFluxSyncTransfer()
	if err != nil {
		return "The Flux sync acknowledgement is unreadable"
	}
	request := live.Spec.FluxSyncTransfer
	if ack != nil && (request == nil || request.ID != ack.ID || ack.BootID != s.BootID) {
		return "The Flux sync acknowledgement belongs to a different transfer or boot"
	}
	for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
		id, err := machine.ReadFluxRetirement(dir)
		if err != nil || (id != "" && (request == nil || request.ID != id)) || (ack != nil && id != ack.ID) {
			return "Check the Flux sync retirement records on machineState and both slots"
		}
	}
	if ack != nil {
		current, err := factsTree.ReadBootID()
		if err != nil || current != s.BootID {
			return "The boot changed while checking the Flux sync acknowledgement"
		}
		s.RetiredID = ack.ID
	}
	return ""
}

func fluxApprovalWait(live *cluster.Cluster, m *machine.Machine) string {
	request, status := live.Spec.FluxSyncTransfer, live.Status.FluxSyncTransfer
	if request == nil || request.Validate() != nil || !status.Consistent(request.ID) || status.ApprovedID != request.ID {
		return "Waiting for the cluster operator to approve Flux sync transfer"
	}
	if status.ActiveID != request.ID && (m.Metadata.UID == "" || request.Machines[m.Metadata.Name] != m.Metadata.UID) {
		return "This Machine is not a participant in the approved Flux sync transfer"
	}
	return ""
}

func fluxTransferWait(live *cluster.Cluster, running *cluster.Cluster, m *machine.Machine, proof *machine.FluxSyncTransferStatus) string {
	request := live.Spec.FluxSyncTransfer
	if request != nil {
		if wait := fluxApprovalWait(live, m); wait != "" {
			return wait
		}
	}
	if running != nil && running.Spec.FluxSyncTransfer != nil {
		if request == nil || request.ID != running.Spec.FluxSyncTransfer.ID {
			return "Restore the Flux sync transfer recorded by this machine"
		}
		// A later edit to the same document cannot retire the file
		// again. A release upgrade must still be able to proceed.
		return ""
	}
	if request == nil {
		return ""
	}
	if !fluxStorageDeclared(m.Spec.Storage) {
		return errFluxStorage.Error()
	}
	if proof != nil && proof.Problem != "" {
		return proof.Problem
	}
	if proof != nil && proof.CheckedID == "" && proof.RetiredID == request.ID && live.Status.FluxSyncTransfer.AdoptedID == request.ID {
		return ""
	}
	if proof == nil || proof.CheckedID != request.ID {
		return "Waiting for both slots to verify for this Flux sync transfer"
	}
	return ""
}

// Adoption and an acknowledgement from this boot together establish
// that the host no longer acts on a branch or path edit. Keep the
// proven document as it ran, even while rolling back the OS.
func fluxParametersBelongToOperator(live *cluster.Cluster, running runningCluster, proof *machine.FluxSyncTransferStatus) bool {
	request := live.Spec.FluxSyncTransfer
	status := live.Status.FluxSyncTransfer
	return request != nil && status.AdoptedID == request.ID && status.Consistent(request.ID) &&
		proof != nil && proof.RetiredID == request.ID && running.doc != nil &&
		running.doc.Metadata.Name == live.Metadata.Name && cluster.TransferredFluxOnly(running.doc.Spec, live.Spec)
}
