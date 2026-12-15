package main

// This file decides how a machine moves to its Machine spec. Sysctls
// apply while the system runs. Storage, network, resource limits, and
// a removed module apply only at boot:
//
//   - A filesystem cannot be replaced under a running cluster.
//   - A new address on a running machine would cut its connection to
//     the cluster, and a liken machine has no shell to fix it from.
//   - The kernel has no safe way to unload a driver that is in use.
//
// The operator writes the new manifest to the machineState
// filesystem. At the next boot, init tries it, then promotes or
// rejects it (machine/staging.go). The code here detects drift,
// refuses a spec the machine cannot satisfy, stages the rest, and
// then requests a reboot (rebootPolicy: Auto) or reports that one is
// pending (rebootPolicy: Manual, the default).
//
// The decisions are pure functions of the Machine and the boot's
// facts, and reconcile() does the I/O, so the tests cover the decision
// table without a cluster or a disk.

import (
	"errors"
	"fmt"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

var errDisksUnavailable = errors.New("cannot check the attached disks until the inventory recovers")

// validateStaging checks a storage spec against this machine's actual
// partitions and disks. The CRD's CEL rules cannot do that, because
// they only compare the spec with the last boot's published status.
func validateStaging(spec machine.StorageSpec, facts *machine.MachineStatus) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	for _, role := range spec.Roles() {
		placed := facts.Storage.Role(role.Name)
		if placed != nil && placed.Backing == machine.BackingPartition {
			// A partition can only grow. A role with no size takes the
			// rest of the disk, so giving it a size smaller than its
			// partition is a shrink too.
			if role.Size == "" {
				continue
			}
			declared, err := machine.ParseSize(role.Size)
			if err != nil {
				return err
			}
			if declared < placed.CapacityBytes {
				// The usual cause is a reinstall that laid out the disk
				// differently from the Machine document, which survives a
				// reinstall. So the message says to edit the document and
				// gives a size that passes.
				return fmt.Errorf("storage role %s: the spec declares %s and the partition is %s, but a storage role can only grow. Declare %s or more. If the machine was reinstalled with a different layout, edit its Machine document to the layout it has now",
					role.Name, role.Size, machine.SizeText(placed.CapacityBytes), machine.SizeText(placed.CapacityBytes))
			}
			continue
		}
		// An installed boot cannot claim a disk. The inventory lists
		// attached disks, but only a role assigned this boot confirms
		// that the machine has a partition for it.
		if facts.Boot.Slot != "" {
			return fmt.Errorf("storage role %s has no partition assigned this boot. An installed machine cannot create one on %s", role.Name, role.Device)
		}
		if facts.Hardware.BlockDevices == nil {
			return errDisksUnavailable
		}
		switch matches := machine.DisksNamed(role.Device, facts.Hardware.BlockDevices); len(matches) {
		case 1:
			continue
		case 0:
			return fmt.Errorf("storage role %s: device %s is not one of the block devices of this machine (%s)",
				role.Name, role.Device, deviceNames(facts.Hardware.BlockDevices))
		default:
			return fmt.Errorf("storage role %s: device %s names multiple disks (%s)", role.Name, role.Device, deviceNames(matches))
		}
	}
	return nil
}

func deviceNames(disks []machine.BlockDevice) string {
	var names []string
	for _, d := range disks {
		names = append(names, d.Name)
	}
	if len(names) == 0 {
		return "none attached"
	}
	return strings.Join(names, ", ")
}

// renderManifest returns the bytes to stage and their hash: a Machine
// document with the whole spec, sysctls included, and no status.
// sigs.k8s.io/yaml marshals through JSON with sorted keys, so the same
// spec always gives the same bytes and the same hash. The hash
// identifies the spec in staging, in rejection records, and in the
// boot's facts.
func renderManifest(name string, spec machine.MachineSpec) ([]byte, string, error) {
	doc := machine.Machine{
		APIVersion: api.APIVersion,
		Kind:       "Machine",
		Metadata:   api.ObjectMeta{Name: name},
		Spec:       spec,
	}
	body, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, "", err
	}
	return body, machine.ManifestHash(body), nil
}

// A turn records whether the machine may reboot or restart k3s now. A
// machine with no Cluster does so whenever it needs to. A cluster
// member waits until it has both an entry in the Cluster's
// status.rebootTurns and cluster-operator's RebootApproved condition
// (turn.go).
type turn int

const (
	turnStandalone turn = iota // no Cluster
	turnAwaiting               // cluster member that lacks the entry, the grant, or both
	turnGranted                // cluster member with an entry in status.rebootTurns and RebootApproved
)

// A convergence is the result of one decision: the condition to
// publish and the side effects that reconcile() performs.
type convergence struct {
	requested      string
	awaiting       string
	condition      api.Condition
	stage          bool                       // write manifest to the machineState filesystem
	requestReboot  bool                       // ask init to reboot
	requestRestart bool                       // ask init to restart k3s
	requestLoad    bool                       // ask init to load the added modules and serio entries into the running kernel
	withdraw       bool                       // delete the staged manifest
	clearRejection bool                       // delete the rejection record
	manifest       []byte                     // the bytes to stage
	hash           string                     // the hash of manifest
	pending        *machine.PendingDisruption // the status.pending entry, while the document waits for a reboot or restart
	keepBootNext   string                     // the request whose BootNext the reboot keeps (hold.go)
}

// converged, notConverged, and convergenceUnknown build a condition.
// Each staged document reports under its own condition type, such as
// SpecConverged or ClusterConverged, so the type is a parameter.
func converged(condType, reason, message string) api.Condition {
	return api.Condition{Type: condType, Status: api.ConditionTrue, Reason: reason, Message: message}
}

func notConverged(condType, reason, message string) api.Condition {
	return api.Condition{Type: condType, Status: api.ConditionFalse, Reason: reason, Message: message}
}

func convergenceUnknown(condType, reason, message string) api.Condition {
	return api.Condition{Type: condType, Status: api.ConditionUnknown, Reason: reason, Message: message}
}

// factsIncomplete is the result when there are no facts, or the facts
// have no boot record, as from an older init. The condition is
// Unknown and nothing happens, because a decision made from missing
// facts could reboot a machine by mistake.
func factsIncomplete(condType string) convergence {
	return convergence{condition: convergenceUnknown(condType, "FactsIncomplete",
		"The machine's facts have no boot record yet")}
}

// machineStateEphemeral is the result when the machineState role is
// backed by memory, because a document staged there is lost at the
// reboot that would apply it.
func machineStateEphemeral(condType, what string) convergence {
	return convergence{condition: notConverged(condType, "MachineStateEphemeral",
		fmt.Sprintf("machineState is backed by memory, so there is no durable filesystem to stage %s into. Declare machineState in the machine's manifest", what))}
}

// convergedWithCleanup returns cond with a request to delete any
// staged document and any rejection record. When the boot already
// runs the spec, a staged document is from an edit that was reverted,
// and the next boot would apply it. A rejection record blocks a spec
// that is no longer requested.
func convergedWithCleanup(cond api.Condition, stagedHash string, rejection *machine.Rejection) convergence {
	return convergence{
		condition:      cond,
		withdraw:       stagedHash != "",
		clearRejection: rejection != nil,
	}
}

// gateDisruption sets c's condition and requests for a staged
// document that needs a reboot, or a k3s restart when restart is set.
// It always records the document in status.pending. Every document
// passes its own messages, but the reasons and their order are the
// same for all of them:
//
//   - Under Manual, only a person's own reboot request supplies its
//     approval here. Document approvals must cover the whole set of
//     staged inputs. Save both messages for that later decision.
//   - A cluster member without a turn gets AwaitingTurn, for a reboot
//     and a restart alike, so cluster-operator orders both in one
//     queue. A restart waits for a turn too, because on a leader it
//     restarts the embedded datastore, which can lose quorum as a
//     reboot can.
//   - Otherwise the result asks init to reboot or to restart k3s.
func gateDisruption(c *convergence, condType string, policy machine.RebootPolicy, t turn, restart bool, approval, summary, pending, awaiting, requested string) {
	c.requested, c.awaiting = requested, awaiting
	kind := machine.DisruptionReboot
	pendingReason, requestedReason := "RebootPending", "RebootRequested"
	if restart {
		kind = machine.DisruptionRestart
		pendingReason, requestedReason = "RestartPending", "RestartRequested"
	}
	c.pending = &machine.PendingDisruption{
		Condition: condType, Kind: kind, Hash: c.hash, Summary: summary,
	}
	switch {
	case policy != machine.RebootAuto && !approvedByRequest(approval, c.hash):
		c.condition = notConverged(condType, pendingReason, pending)
	case t == turnAwaiting:
		c.condition = notConverged(condType, "AwaitingTurn", awaiting)
	default:
		c.requestReboot = !restart
		c.requestRestart = restart
		c.condition = notConverged(condType, requestedReason, requested)
	}
}

// decideConvergence compares the Machine's spec with what this boot
// applied, and decides what to stage and whether to request a reboot.
func (d document) decideConvergence(m *machine.Machine, facts *machine.MachineStatus, load *machine.ModuleLoad, t turn) convergence {
	rejection, stagedHash := d.rejection, d.before
	if facts == nil || facts.Boot.ManifestSource == "" {
		return factsIncomplete("SpecConverged")
	}

	changes := machine.CompareHost(m.Spec, facts.Boot)
	diffs := strings.Join(changes.Differences, "; ")
	switch changes.Kind {
	case machine.HostUnknown:
		return convergence{condition: convergenceUnknown("SpecConverged", "FactsIncomplete", diffs)}
	case machine.HostUnchanged:
		return convergedWithCleanup(
			converged("SpecConverged", "Converged", "This boot applied the current spec"),
			stagedHash, rejection)
	}

	manifest, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		return convergence{condition: notConverged("SpecConverged", "StagingFailed", "The spec is not staged: "+err.Error())}
	}

	if err := validateFluxStorage(m.Spec.Storage, m.Status.FluxSyncTransfer); err != nil {
		return convergence{withdraw: stagedHash == hash, condition: notConverged("SpecConverged", "StagingRejected", err.Error())}
	}
	if rejection != nil && rejection.Hash == hash {
		return convergence{condition: notConverged("SpecConverged", "RejectedLastBoot",
			fmt.Sprintf("init rejected this spec at boot: %s. The operator does not stage a rejected spec again, so change the spec", rejection.Reason))}
	}
	// A live load can leave a reorder pending. After a partial
	// load the proven hash also stays unchanged while the running
	// kernel has extra drivers. Reverting to the proven document
	// must replace the abandoned stage and schedule their removal.
	// Other drift under the same hash risks a reboot loop.
	partial := changes.RemovalsOnly && load != nil && load.Outcome == machine.ModuleLoadIncomplete && load.Matches(facts.Boot, load.ObservedHash)
	if facts.Boot.ManifestHash == hash && changes.Kind != machine.HostNextBoot && !partial {
		return convergence{condition: notConverged("SpecConverged", "BootMismatch",
			fmt.Sprintf("The facts report that this boot applied the spec, but the spec differs from the boot's record (%s). The operator does not reboot while the two disagree. This is a defect in liken", diffs))}
	}
	if facts.Storage.MachineState.Backing != machine.BackingPartition {
		return machineStateEphemeral("SpecConverged", "a manifest")
	}
	// Init validates the network spec at boot too. Checking here saves
	// a reboot that ends on the proven manifest with a rejection
	// record. Whether the machine has a port with each declared name
	// is known only at boot.
	if err := m.Spec.Network.Validate(); err != nil {
		return convergence{condition: notConverged("SpecConverged", "StagingRejected", "The spec is not staged: "+err.Error())}
	}
	// Init skips a resource limit it cannot apply and boots anyway, so
	// a typo would cost a reboot, apply nothing, and show only on the
	// console. Refusing here reports it in the condition.
	if err := machine.ValidateRlimits(m.Spec.Rlimits); err != nil {
		return convergence{condition: notConverged("SpecConverged", "StagingRejected", "The spec is not staged: "+err.Error())}
	}
	// The API server refuses the same serio entries, so this check
	// fails only for a spec that the API server did not validate.
	if err := machine.ValidateSerio(m.Spec.Serio); err != nil {
		return convergence{condition: notConverged("SpecConverged", "StagingRejected", "The spec is not staged: "+err.Error())}
	}
	if err := validateStaging(m.Spec.Storage, facts); err != nil {
		if errors.Is(err, errDisksUnavailable) {
			return convergence{condition: convergenceUnknown("SpecConverged", "DiskInventoryUnavailable", "Staging waits for a complete list of attached disks")}
		}
		return convergence{condition: notConverged("SpecConverged", "StagingRejected", "The spec is not staged: "+err.Error())}
	}

	c := convergence{
		manifest: manifest,
		hash:     hash,
		stage:    stagedHash != hash, // skip the write when these exact bytes are staged already
	}

	switch changes.Kind {
	case machine.HostNextBoot:
		c.condition = notConverged("SpecConverged", "StagedForNextBoot",
			fmt.Sprintf("The spec (%.12s) is staged for the next boot. The machine loads the modules in the new order at its next boot, without a reboot turn: %s", hash, diffs))
		return c
	case machine.HostLiveLoad:
		c.requestLoad = true
		c.condition = notConverged("SpecConverged", "LoadRequested",
			fmt.Sprintf("A module load is requested to apply the staged spec (%.12s) in place: %s", hash, diffs))
		return c
	}

	gateDisruption(&c, "SpecConverged", m.Spec.RebootPolicyOrDefault(), t, false,
		"",
		"the machine spec: "+diffs,
		fmt.Sprintf("The spec (%.12s) is staged for the next boot. rebootPolicy is Manual, so reboot the machine or set rebootPolicy to Auto to apply it: %s", hash, diffs),
		fmt.Sprintf("The spec (%.12s) is staged for the next boot and waits for a reboot turn from the cluster: %s", hash, diffs),
		fmt.Sprintf("A reboot is requested to apply the staged spec (%.12s): %s", hash, diffs))
	return c
}

// A live load can leave the running order different from the proven
// one. A partial load can leave additions out of the proven document
// altogether. If the person keeps what is running, withdrawing the
// stage would undo that choice on the next boot.
func (d *document) decideMachine(m *machine.Machine, facts *machine.MachineStatus, load *machine.ModuleLoad, t turn) {
	if d.err != nil {
		return
	}
	d.convergence = d.decideConvergence(m, facts, load, t)
	if d.condition.Reason != "Converged" || (len(facts.Boot.Modules) == 0 && len(facts.Boot.Serio) == 0) {
		return
	}
	proven, err := d.store.LoadProven()
	if err != nil {
		d.err = err
		return
	}
	// A boot can use its seed even when saving the first proven
	// manifest failed. Compare the original bytes before discarding
	// a partially applied stage on that boot too.
	if proven == nil && facts.Boot.ManifestSource == machine.ManifestSourceSeed && facts.Storage.MachineState.Backing == machine.BackingPartition {
		proven, err = runningMachineManifest(facts.Boot.ManifestHash)
		if err != nil {
			d.err = err
			return
		}
	}
	if proven == nil || machine.ManifestHash(proven) != facts.Boot.ManifestHash {
		return
	}
	doc, _, err := machine.ParseKnown(proven)
	if err != nil {
		d.err = err
		return
	}
	drivers, _ := machine.ModuleSetDiff(facts.Boot.Modules, doc.Spec.Modules)
	attachments, _ := machine.SerioSetDiff(facts.Boot.Serio, doc.Spec.Serio)
	if len(drivers) == 0 && len(attachments) == 0 && len(machine.ModuleOrderDrift(facts.Boot.Modules, doc.Spec.Modules)) == 0 {
		return
	}
	manifest, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		d.err = err
		return
	}
	d.convergence = convergence{
		hash: hash, manifest: manifest, stage: d.before != hash,
		condition: notConverged("SpecConverged", "StagedForNextBoot",
			fmt.Sprintf("The running drivers or their order differ from the proven spec. The spec (%.12s) is staged to keep the running configuration at the next boot", hash)),
	}
}
