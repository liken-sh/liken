package main

import (
	"bytes"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// The restart records its attempt before committing retirement. A
// power cut on either side of that write can leave init running the
// previous document with a rejection of the immutable transfer.
// After checking approval, membership and slots, allow only the exact
// rejected bytes obtained by adding the request to that proven copy.
func retryInterruptedTransfer(d *document, live *cluster.Cluster, facts *machine.MachineStatus, running runningCluster) bool {
	if d.rejection == nil || d.rejection.Reason != cluster.InterruptedTrialReason ||
		live.Spec.FluxSyncTransfer == nil || running.doc == nil || running.doc.Spec.FluxSyncTransfer != nil ||
		facts == nil || facts.Boot.ClusterManifestSource != machine.ManifestSourceProven ||
		facts.Boot.ClusterManifestHash != machine.ManifestHash(running.raw) {
		return false
	}
	proven, err := d.store.LoadProven()
	if err != nil || !bytes.Equal(proven, running.raw) {
		return false
	}
	spec := running.doc.Spec
	spec.FluxSyncTransfer = live.Spec.FluxSyncTransfer
	_, hash, err := renderCluster(running.doc.Metadata.Name, spec)
	if err != nil || hash != d.rejection.Hash {
		return false
	}
	_, desired, err := renderCluster(live.Metadata.Name, live.Spec)
	return err == nil && desired == hash
}
