package main

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

func (c convergence) returnsToProven() bool {
	return c.condition.Type == "VersionConverged" && c.pending != nil && len(c.manifest) == 0
}

// With no trial staged, init puts the proven slot first on reboot.
// Include the target in the approval so a new release needs a new turn.
func returnHash(proven []byte, live *cluster.Cluster) string {
	target := live.Spec.Version
	entry := live.Spec.Releases.Entry(target)
	if entry == nil {
		return ""
	}
	return machine.ManifestHash([]byte("return\n" + machine.ManifestHash(proven) + "\n" + target + "\n" + entry.Digest))
}

func returnToProven(store machine.ManifestStore, proven []byte, record *machine.SystemRelease, live *cluster.Cluster, m *machine.Machine, facts *machine.MachineStatus, t turn, out *passOutcome) convergence {
	attempted, err := store.LoadAttempted()
	if err != nil {
		return releaseFailure(out, err)
	}
	if strings.HasPrefix(attempted, "return:") && attempted != "return:"+machine.BootID(facts.Boot) {
		return convergence{condition: notConverged("VersionConverged", "ReturnFailed", fmt.Sprintf("The machine rebooted but did not return to proven slot %s. Check the boot order and boot slot %s before upgrading", record.Slot, record.Slot))}
	}
	c := convergence{hash: returnHash(proven, live)}
	summary := fmt.Sprintf("return to proven slot %s (%s)", record.Slot, record.Version)
	if record.Version != live.Spec.Version {
		summary += " before downloading " + live.Spec.Version
	}
	gateDisruption(&c, "VersionConverged", m.Spec.RebootPolicyOrDefault(), t, false, "", summary,
		"Approve a reboot to "+summary, "Waiting for a turn to "+summary, "Requested a reboot to "+summary)
	return c
}

// Record the originating boot before publishing the intent. A failed
// publish can retry on this boot. A second boot on the wrong slot must
// stop, even if firmware keeps skipping the proven entry. Trial readers
// compare the marker with a document hash, which cannot start with return:.
func validateReleaseReturn(store machine.ManifestStore, c convergence, live *cluster.Cluster, bootID string) error {
	if bootID == "" || live == nil {
		return fmt.Errorf("the boot or Cluster is unknown")
	}
	raw, err := store.LoadProven()
	if err != nil {
		return err
	}
	if raw == nil || c.hash == "" || returnHash(raw, live) != c.hash {
		return fmt.Errorf("the proven slot or release target changed")
	}
	staged, err := store.LoadStaged()
	if err != nil {
		return err
	}
	if staged != nil {
		return fmt.Errorf("a release is staged for trial")
	}
	return store.WriteAttempted("return:" + bootID)
}
