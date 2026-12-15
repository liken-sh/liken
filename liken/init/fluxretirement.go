package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
	"sigs.k8s.io/yaml"
)

// An older proven document can still enable Flux after a failed trial.
// The decision to stop writing its sync objects must outlive that trial.
type fluxRetirement struct {
	durable  bool
	id       string
	synced   bool
	bootID   string
	launchID string
}

func prepareFluxRetirement(root string, storage machine.StorageStatus, doc *cluster.Cluster, source machine.ManifestSource, seedPath string) (fluxRetirement, error) {
	r := fluxRetirement{durable: storage.MachineState.Backing == machine.BackingPartition &&
		storage.SystemA.Backing == machine.BackingPartition && storage.SystemB.Backing == machine.BackingPartition}
	// The operator stages an approved request. A replacement machine
	// arrives with the request in its seed. A proven transfer must
	// already have a decision on disk.
	allowNew := source == machine.ManifestSourceStaged || source == machine.ManifestSourceSeed
	if source != machine.ManifestSourceSeed {
		// On recovery media the seed can be newer than the entire
		// restored disk, including both slots and machineState.
		seed, err := recoveryTransfer(seedPath)
		if err != nil {
			return r, err
		}
		if seed != nil {
			if doc == nil || doc.Spec.FluxSyncTransfer == nil {
				// Require an existing decision. The restored document
				// alone would let this host seed Flux again.
				err := r.ensure(root, &cluster.Cluster{Spec: cluster.ClusterSpec{FluxSyncTransfer: seed}}, false)
				return r, err
			}
			request := doc.Spec.FluxSyncTransfer
			if request.ID != seed.ID || request.SourceUID != seed.SourceUID || request.SyncUID != seed.SyncUID ||
				!maps.Equal(request.Machines, seed.Machines) {
				return r, errors.New("the Flux sync transfer on disk conflicts with the recovery seed")
			}
		}
	}
	err := r.ensure(root, doc, allowNew)
	return r, err
}

// The selected document has already passed strict parsing. An unused
// seed can contain fields that a fallback release does not understand.
// Only its transfer request constrains that fallback.
func recoveryTransfer(path string) (*cluster.FluxSyncTransfer, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var seed struct {
		Spec struct {
			Transfer *cluster.FluxSyncTransfer `json:"fluxSyncTransfer"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(raw, &seed); err != nil {
		return nil, fmt.Errorf("checking the Flux transfer in %s: %w", path, err)
	}
	return seed.Spec.Transfer, seed.Spec.Transfer.Validate()
}

type fluxMarkers struct {
	decision string
	guards   [2]string
}

func readFluxMarkers(root string) (fluxMarkers, error) {
	var markers fluxMarkers
	id, err := machine.ReadFluxRetirement(root)
	if err != nil {
		return markers, err
	}
	markers.decision = id
	for i, slot := range []string{"A", "B"} {
		guard, err := machine.ReadFluxRetirement(slotMountPath(slot))
		if err != nil {
			return markers, err
		}
		if guard != "" && guard != id {
			return markers, fmt.Errorf("slot %s records Flux sync transfer %s but machineState records %q", slot, guard, id)
		}
		markers.guards[i] = guard
	}
	return markers, nil
}

func (r *fluxRetirement) ensure(root string, doc *cluster.Cluster, allowNew bool) error {
	markers, err := readFluxMarkers(root)
	if err != nil {
		return err
	}
	id := markers.decision
	if r.id != "" && id != r.id {
		return fmt.Errorf("machineState lost the decision for Flux sync transfer %s", r.id)
	}
	if doc != nil && doc.Spec.FluxSyncTransfer != nil {
		request := doc.Spec.FluxSyncTransfer
		if err := request.Validate(); err != nil {
			return err
		}
		if id == "" && allowNew {
			id = request.ID
		}
		if id != request.ID {
			return fmt.Errorf("the Flux sync transfer %s conflicts with machineState decision %q", request.ID, id)
		}
	}
	if id == "" {
		return nil
	}
	if !r.durable {
		return errors.New("a Flux sync transfer requires machineState and both system slots on disk")
	}
	if r.synced && markers.guards == [2]string{id, id} {
		return nil
	}
	r.synced = false
	// Recheck the actual slots before committing. A release staged
	// since approval may have replaced one of the two fallback paths.
	if markers.decision == "" {
		for _, slot := range []string{"A", "B"} {
			if _, _, err := machine.ReadFluxSlot(slotMountPath(slot)); err != nil {
				return fmt.Errorf("checking slot %s before Flux sync transfer: %w", slot, err)
			}
		}
		if err := machine.WriteDurable(filepath.Join(root, machine.FluxSyncRetiredFile), []byte(id+"\n")); err != nil {
			return err
		}
	} else if err := syncDirectory(root); err != nil {
		// A previous rename may have succeeded before its fsync failed.
		return err
	}
	r.id = id
	// A crash can leave one or both slots unmarked. Only a matching
	// machineState decision lets us finish installing those guards.
	for i, slot := range []string{"A", "B"} {
		dir := slotMountPath(slot)
		if markers.guards[i] == "" {
			if err := machine.WriteDurable(filepath.Join(dir, machine.FluxSyncRetiredFile), []byte(id+"\n")); err != nil {
				return err
			}
		}
		if err := flushTrialSlot(dir); err != nil {
			return fmt.Errorf("flushing the Flux sync guard on slot %s: %w", slot, err)
		}
	}
	r.synced = true
	return nil
}

// K3s watches both directories. Only remove these files after the old
// process exits, and repeat before every launch, including crash recovery.
func (s *restartState) prepareFluxLaunch() error {
	s.flux.launchID = ""
	if err := s.flux.ensure(s.root, s.clusterDoc, false); err != nil {
		return err
	}
	if s.flux.id == "" {
		return nil
	}
	for _, dir := range []string{k3sManifestsDir, filepath.Dir(k3sManifestsDir)} {
		if err := os.Remove(filepath.Join(dir, "flux-sync.yaml")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	// A restart can record a decision while the outgoing child is
	// running. Its READY must never acknowledge the incoming transfer.
	s.flux.launchID = s.flux.id
	return nil
}

// A release may already be staged when init retires its local seed.
// Check the exact release the firmware is about to try.
func checkFluxTrial(root, mount string, record *machine.SystemRelease) error {
	markers, err := readFluxMarkers(root)
	if err != nil || markers.decision == "" {
		return err
	}
	if markers.guards != [2]string{markers.decision, markers.decision} {
		return errors.New("a system slot lacks its Flux sync guard")
	}
	_, digest, err := machine.ReadFluxSlot(mount)
	if err != nil {
		return err
	}
	if digest != record.ReleaseDigest {
		return errors.New("the slot changed during the Flux sync compatibility check")
	}
	return nil
}
