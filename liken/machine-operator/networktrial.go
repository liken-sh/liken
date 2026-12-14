package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// A test of a whole pass points these paths at the files of one boot.
var machineFiles = struct {
	store            machine.ManifestStore
	manifest, bootID string
}{machine.MachineManifests(machine.MachineStateDir), machine.BootManifestPath, "/proc/sys/kernel/random/boot_id"}

// A cached Node can survive an API outage. During a network trial,
// use a direct read for the whole pass and require the kubelet to
// have reported this boot before replacing the last working manifest.
func (r *reader) nodeForBoot(name string, boot *machine.BootStatus, out *passOutcome) (*nodeObject, *api.Condition, error) {
	trial, hold := networkTrialForBoot(boot, out)
	if !trial {
		n, err := r.node(name)
		return n, hold, err
	}
	n, err := informer.ReadFresh[nodeObject](r.client, r.nodeVersions, name, nodesPath+"/"+name)
	if err != nil {
		return n, waitingForNetworkProof(out, err), err
	}
	if err := proveNetworkTrial(n, boot.ManifestHash); err != nil {
		return n, waitingForNetworkProof(out, err), nil
	}
	out.wrote("promoting the Machine manifest after rejoining the cluster")
	boot.ManifestSource = machine.ManifestSourceProven
	boot.Rejection = nil
	return n, nil, nil
}

// The fallback slot sees a rejected manifest throughout a trial. While
// the attempted marker matches, this boot can still prove that manifest.
func networkTrialForBoot(boot *machine.BootStatus, out *passOutcome) (bool, *api.Condition) {
	if boot.ManifestSource != machine.ManifestSourceStaged {
		return false, nil
	}
	store := machineFiles.store
	previous, err := store.LoadProven()
	if err != nil {
		return false, waitingForNetworkProof(out, err)
	}
	if previous != nil && machine.ManifestHash(previous) == boot.ManifestHash {
		// Init's facts retain the source it booted even after promotion.
		boot.ManifestSource = machine.ManifestSourceProven
		boot.Rejection = nil
		return false, nil
	}
	attempted, err := store.LoadAttempted()
	if err != nil {
		return false, waitingForNetworkProof(out, err)
	}
	if attempted != "" && attempted == boot.ManifestHash {
		boot.Rejection = nil
		return true, nil
	}
	rejection, err := store.LoadRejection()
	if err != nil {
		return false, waitingForNetworkProof(out, err)
	}
	if rejection != nil && rejection.Hash == boot.ManifestHash {
		boot.Rejection = rejection
		c := notConverged("SpecConverged", "RejectedLastBoot", "Init rejected this network change: "+rejection.Reason)
		return false, &c
	}

	// An ordinary boot can fail to promote its stage. Until its
	// applied bytes are durable, a no-drift pass must not withdraw
	// the only copy that survives a reboot.
	if err := proveOrdinaryBoot(store, previous, boot.ManifestHash); err != nil {
		return false, waitingForNetworkProof(out, err)
	}
	out.wrote("recording the running Machine manifest as proven")
	boot.ManifestSource = machine.ManifestSourceProven
	boot.Rejection = nil
	return false, nil
}

func proveOrdinaryBoot(store machine.ManifestStore, previous []byte, hash string) error {
	raw, err := runningMachineManifest(hash)
	if err != nil {
		return err
	}
	staged, err := store.LoadStaged()
	if err != nil {
		return err
	}
	if staged == nil || machine.ManifestHash(staged) != hash {
		return fmt.Errorf("the staged Machine no longer matches the running manifest %.12s", hash)
	}
	current, _, err := machine.ParseKnown(raw)
	if err != nil {
		return err
	}
	if previous != nil {
		old, _, err := machine.ParseKnown(previous)
		if err != nil {
			return err
		}
		if len(machine.NetworkDrift(current.Spec.Network, &old.Spec.Network)) != 0 {
			return fmt.Errorf("the attempted marker does not match the network edit %.12s", hash)
		}
	}
	return store.WriteProven(raw)
}

func waitingForNetworkProof(out *passOutcome, err error) *api.Condition {
	if err == nil {
		return nil
	}
	out.failSoon("proving the Machine manifest", err)
	c := notConverged("SpecConverged", "Proving", "The operator is waiting for proof that this boot rejoined the cluster: "+err.Error())
	return &c
}

func proveNetworkTrial(node *nodeObject, hash string) error {
	id, err := os.ReadFile(machineFiles.bootID)
	if err != nil {
		return err
	}
	if node.Status.NodeInfo.BootID == "" || node.Status.NodeInfo.BootID != strings.TrimSpace(string(id)) {
		return fmt.Errorf("the Node %s has not reported this boot ID", node.Metadata.Name)
	}
	if _, err := runningMachineManifest(hash); err != nil {
		return err
	}
	// Init can reject the trial while the Node read is in flight.
	// ResolveNetworkTrial checks the marker and trial bytes under lock.
	won, err := machineFiles.store.ResolveNetworkTrial(hash, "")
	if err != nil {
		return err
	}
	if !won {
		return fmt.Errorf("the trial manifest or attempted marker no longer matches %.12s", hash)
	}
	return nil
}

func runningMachineManifest(hash string) ([]byte, error) {
	raw, err := os.ReadFile(machineFiles.manifest)
	if err != nil {
		return nil, err
	}
	if hash == "" || machine.ManifestHash(raw) != hash {
		return nil, errors.New("the running Machine manifest does not match the boot facts")
	}
	return raw, nil
}
