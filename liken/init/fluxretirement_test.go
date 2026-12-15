package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

const fluxTransferID = "00112233-4455-6677-8899-aabbccddeeff"

func requestTransfer(spec *cluster.ClusterSpec) {
	spec.FluxSyncTransfer = &cluster.FluxSyncTransfer{
		ID:        fluxTransferID,
		Machines:  map[string]string{"node-1": "uid-1"},
		SourceUID: "source", SyncUID: "sync",
	}
}

func fluxHost(t *testing.T) *restartFixture {
	t.Helper()
	featureFixture(t)
	f := newRestartFixture(t)
	f.state.actuateFeatures = actuateFeatures
	f.state.clusterDoc.Spec.Features = map[string]*cluster.FeatureConfig{
		"flux": {"repository": "ssh://git@forge.example/fleet.git"},
	}
	f.state.flux = fluxRetirement{durable: true, bootID: "boot-one"}
	for _, slot := range []string{"A", "B"} {
		dir, _ := slotHoldingRelease(t, slot, "0.1.0")
		markFluxRelease(t, dir)
	}
	return f
}

func requireFluxMarker(t *testing.T, root string) {
	t.Helper()
	for _, dir := range []string{root, slotMountPath("A"), slotMountPath("B")} {
		if got, err := machine.ReadFluxRetirement(dir); got != fluxTransferID || err != nil {
			t.Fatalf("retirement in %s = %q, %v", dir, got, err)
		}
	}
}

func requireNoFluxSeed(t *testing.T) {
	t.Helper()
	for _, dir := range []string{k3sManifestsDir, filepath.Dir(k3sManifestsDir)} {
		if _, err := os.Stat(filepath.Join(dir, "flux-sync.yaml")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Flux seed in %s, stat error %v", dir, err)
		}
	}
}

func TestFluxRetirementStopsSeedingBeforeTheRestartAndCleansOnlyAfterStop(t *testing.T) {
	f := fluxHost(t)
	seed := filepath.Join(k3sManifestsDir, "flux-sync.yaml")
	legacy := filepath.Join(filepath.Dir(k3sManifestsDir), "flux-sync.yaml")
	writeTreeFile(t, seed, "old")
	writeTreeFile(t, legacy, "older")
	f.stageCluster(t, requestTransfer)
	if !f.apply(t, "transfer Flux") {
		t.Fatal("the transfer did not restart k3s")
	}
	requireFluxMarker(t, f.root)
	for _, path := range []string{seed, legacy} {
		if raw, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(raw), "old") {
			t.Fatalf("changed the watched file before stop, %q, %v", raw, err)
		}
	}
	s := k3sSupervisor{restarter: f.state, tree: f.state.tree}
	s.readyFrom(1, &fakeK3s{number: 1})
	if got, err := s.tree.ReadFluxSyncTransfer(); got != nil || err != nil {
		t.Fatalf("outgoing child published %v, %v", got, err)
	}
	if err := f.state.prepareFluxLaunch(); err != nil {
		t.Fatal(err)
	}
	requireNoFluxSeed(t)
	s.waiting = true
	s.readyFrom(1, &fakeK3s{number: 2})
	if got, err := s.tree.ReadFluxSyncTransfer(); got != nil || err != nil {
		t.Fatalf("wrong PID published %v, %v", got, err)
	}
	s.readyFrom(2, &fakeK3s{number: 2})
	if got, err := s.tree.ReadFluxSyncTransfer(); err != nil || got == nil || got.ID != fluxTransferID || got.BootID != "boot-one" {
		t.Fatalf("replacement published %v, %v", got, err)
	}
	writeTreeFile(t, legacy, "reappeared")
	if err := f.state.prepareFluxLaunch(); err != nil {
		t.Fatal(err)
	}
	requireNoFluxSeed(t)
}

func TestFluxRetirementSurvivesAnOlderDocumentAndCredentialsOnlyRestart(t *testing.T) {
	f := fluxHost(t)
	writeTreeFile(t, filepath.Join(f.root, machine.FluxSyncRetiredFile), fluxTransferID+"\n")
	writeTreeFile(t, filepath.Join(slotMountPath("B"), machine.FluxSyncRetiredFile), fluxTransferID+"\n")
	if err := f.state.flux.ensure(f.root, f.state.clusterDoc, false); err != nil {
		t.Fatal(err)
	}
	requireFluxMarker(t, f.root)
	f.stageCredentials(t)
	if !f.apply(t, "credentials") {
		t.Fatal("the credentials did not restart k3s")
	}
	requireNoFluxSeed(t)
}

func TestFluxRetirementFreshSeedAndStagedBootAcknowledgeOnFirstReady(t *testing.T) {
	for _, source := range []machine.ManifestSource{machine.ManifestSourceSeed, machine.ManifestSourceStaged} {
		t.Run(string(source), func(t *testing.T) {
			f := fluxHost(t)
			requestTransfer(&f.state.clusterDoc.Spec)
			disk := machine.StorageRoleStatus{Backing: machine.BackingPartition}
			storage := machine.StorageStatus{MachineState: disk, SystemA: disk, SystemB: disk}
			retirement, err := prepareFluxRetirement(f.root, storage, f.state.clusterDoc, source, writeSeed(t, sampleCluster))
			if err != nil {
				t.Fatal(err)
			}
			requireFluxMarker(t, f.root)
			f.state.flux = retirement
			f.state.flux.bootID = "boot-two"
			statuses := actuateFeatures(f.state.clusterDoc, "node-2", retirement.id != "")
			if len(statuses) != 1 || statuses[0].State != machine.FeatureActive {
				t.Fatalf("Flux controller installation failed, %v", statuses)
			}
			requireNoFluxSeed(t)
			if err := f.state.prepareFluxLaunch(); err != nil {
				t.Fatal(err)
			}
			s := k3sSupervisor{restarter: f.state, tree: f.state.tree}
			s.readyFrom(5, &fakeK3s{number: 5})
			if got, err := s.tree.ReadFluxSyncTransfer(); err != nil || got == nil || got.ID != fluxTransferID || got.BootID != "boot-two" {
				t.Fatalf("first launch published %v, %v", got, err)
			}
			if got, err := s.tree.ReadK3sRestart(); got.State != "" || err != nil {
				t.Fatalf("first start counted as a restart, %v, %v", got, err)
			}
		})
	}
}

func TestFluxRetirementRefusesMissingOrConflictingDecisions(t *testing.T) {
	for _, tc := range []struct{ name, state, a, b string }{
		{"lost state", "", fluxTransferID, ""},
		{"lost state with only B surviving", "", "", fluxTransferID},
		{"conflicting guard", fluxTransferID, "", "11112233-4455-6677-8899-aabbccddeeff"},
		{"corrupt guard", fluxTransferID, "torn", ""},
		{"corrupt decision", "torn", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fluxHost(t)
			for dir, id := range map[string]string{f.root: tc.state, slotMountPath("A"): tc.a, slotMountPath("B"): tc.b} {
				if id != "" {
					writeTreeFile(t, filepath.Join(dir, machine.FluxSyncRetiredFile), id+"\n")
				}
			}
			if err := f.state.prepareFluxLaunch(); err == nil {
				t.Fatal("would launch with an uncertain retirement")
			}
			f.stageCluster(t, requestTransfer)
			if restart, err := f.state.apply(machine.RestartIntent{}); restart || err == nil {
				t.Fatalf("restaged request overrode the conflict, restart %v, error %v", restart, err)
			}
		})
	}
}

func TestFluxRetirementNeedsBothCompatibleSlotsAndDurableState(t *testing.T) {
	for _, test := range []string{"unsupported slot", "memory", "missing proven decision"} {
		t.Run(test, func(t *testing.T) {
			f := fluxHost(t)
			requestTransfer(&f.state.clusterDoc.Spec)
			if test == "unsupported slot" {
				slotHoldingRelease(t, "B", "0.2.0")
			}
			f.state.flux.durable = test != "memory"
			if err := f.state.flux.ensure(f.root, f.state.clusterDoc, test != "missing proven decision"); err == nil {
				t.Fatal("accepted a transfer without durable retirement")
			}
			if got, err := machine.ReadFluxRetirement(f.root); got != "" || err != nil {
				t.Fatalf("unexpected retirement %q, %v", got, err)
			}
		})
	}
}

func TestFluxRetirementFailsClosedWhenCleanupFails(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		f := fluxHost(t)
		dir := k3sManifestsDir
		if legacy {
			dir = filepath.Dir(dir)
		}
		writeTreeFile(t, filepath.Join(dir, "flux-sync.yaml", "unexpected"), "blocked")
		writeTreeFile(t, filepath.Join(f.root, machine.FluxSyncRetiredFile), fluxTransferID+"\n")
		if err := f.state.prepareFluxLaunch(); err == nil {
			t.Fatal("would launch k3s with a stale file")
		}
	}
}

func TestFluxRetirementRefusesLegacyTrial(t *testing.T) {
	for _, firmware := range []string{"UEFI", "BIOS"} {
		t.Run(firmware, func(t *testing.T) {
			d := stageB(t, firmware)
			for _, dir := range []string{d.root, slotMountPath("A"), slotMountPath("B")} {
				writeTreeFile(t, filepath.Join(dir, machine.FluxSyncRetiredFile), fluxTransferID+"\n")
			}
			armProvingBoot(d.actuator(), d.root, "A")
			d.checkStore(t, d.a, d.b, "")
			d.checkBoot(t, "A", "A")
		})
	}
}

func TestFluxGuardFlushFailureLeavesARepairableDecision(t *testing.T) {
	f := fluxHost(t)
	f.stageCluster(t, requestTransfer)
	original := flushTrialSlot
	t.Cleanup(func() { flushTrialSlot = original })
	flushTrialSlot = func(string) error { return os.ErrPermission }
	restart, err := f.state.apply(machine.RestartIntent{})
	if restart || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("restart despite failed guard flush, %v, %v", restart, err)
	}
	if got, err := machine.ReadFluxRetirement(f.root); got != fluxTransferID || err != nil {
		t.Fatalf("decision missing after guard failure, %q, %v", got, err)
	}
	if err := f.state.prepareFluxLaunch(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("a process exit bypassed the failed flush, %v", err)
	}
	flushTrialSlot = original
	if !f.apply(t, "retry transfer") {
		t.Fatal("retry did not resume the interrupted transfer")
	}
	requireFluxMarker(t, f.root)
}

func TestFluxRetirementRetriesInitialPublication(t *testing.T) {
	f := fluxHost(t)
	writeTreeFile(t, filepath.Join(f.root, machine.FluxSyncRetiredFile), fluxTransferID+"\n")
	if err := f.state.prepareFluxLaunch(); err != nil {
		t.Fatal(err)
	}
	s := k3sSupervisor{restarter: f.state, tree: f.state.tree}
	writeTreeFile(t, s.tree.Dir, "busy")
	s.readyFrom(7, &fakeK3s{number: 7})
	if s.retryFacts == nil {
		t.Fatal("failed first-start publication did not schedule a retry")
	}
	if err := os.Remove(s.tree.Dir); err != nil {
		t.Fatal(err)
	}
	s.finishRestart()
	if got, err := s.tree.ReadFluxSyncTransfer(); err != nil || got == nil || got.ID != fluxTransferID || s.retryFacts != nil {
		t.Fatalf("publication did not recover, %v, %v", got, err)
	}
}

func TestOrdinaryBootAndRestartLeaveTheFluxSeedAlone(t *testing.T) {
	f := fluxHost(t)
	retirement, err := prepareFluxRetirement(f.root, machine.StorageStatus{}, nil, "", filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatal(err)
	}
	f.state.flux = retirement
	f.stageCredentials(t)
	if !f.apply(t, "credentials") {
		t.Fatal("ordinary credentials restart was blocked")
	}
	if err := f.state.prepareFluxLaunch(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(k3sManifestsDir, "flux-sync.yaml"))
	if err != nil || !strings.Contains(string(raw), "kind: GitRepository") {
		t.Fatalf("ordinary host lost its seed, %q, %v", raw, err)
	}
}

func TestTransferredRecoverySeedCannotBeMaskedByAnOlderDocument(t *testing.T) {
	for _, source := range []machine.ManifestSource{machine.ManifestSourceStaged, machine.ManifestSourceProven} {
		t.Run(string(source), func(t *testing.T) {
			f := fluxHost(t)
			slotHoldingRelease(t, "A", "0.0.1")
			slotHoldingRelease(t, "B", "0.0.2")
			store := machine.ClusterManifests(f.root)
			write := store.WriteProven
			if source == machine.ManifestSourceStaged {
				write = store.WriteStaged
			}
			if err := write([]byte(sampleCluster)); err != nil {
				t.Fatal(err)
			}
			seed := writeSeed(t, transferredSeed)
			var boot machine.BootStatus
			doc, _, err := chooseCluster(f.root, seed, true, &boot)
			if err != nil || boot.ClusterManifestSource != source {
				t.Fatalf("selected %q, %v", boot.ClusterManifestSource, err)
			}
			disk := machine.StorageRoleStatus{Backing: machine.BackingPartition}
			storage := machine.StorageStatus{MachineState: disk, SystemA: disk, SystemB: disk}
			if _, err := prepareFluxRetirement(f.root, storage, doc, source, seed); err == nil {
				t.Fatal("an older document masked the recovery seed's transfer")
			}
			if id, err := machine.ReadFluxRetirement(f.root); err != nil || id != "" {
				t.Fatalf("recovery changed the restored decision, %q, %v", id, err)
			}
		})
	}
}

func TestTransferredRecoverySeedRequiresAConsistentDecision(t *testing.T) {
	f := fluxHost(t)
	seed := writeSeed(t, transferredSeed)
	disk := machine.StorageRoleStatus{Backing: machine.BackingPartition}
	storage := machine.StorageStatus{MachineState: disk, SystemA: disk, SystemB: disk}
	writeTreeFile(t, filepath.Join(f.root, machine.FluxSyncRetiredFile), fluxTransferID+"\n")
	retirement, err := prepareFluxRetirement(f.root, storage, f.state.clusterDoc, machine.ManifestSourceProven, seed)
	if err != nil || retirement.id != fluxTransferID {
		t.Fatalf("matching decision failed, %q, %v", retirement.id, err)
	}
	requestTransfer(&f.state.clusterDoc.Spec)
	f.state.clusterDoc.Spec.FluxSyncTransfer.SourceUID = "replaced"
	if _, err := prepareFluxRetirement(f.root, storage, f.state.clusterDoc, machine.ManifestSourceStaged, seed); err == nil {
		t.Fatal("conflicting request on a restored disk was accepted")
	}
}

func TestRetirementIgnoresOtherFieldsInAnUnusedSeed(t *testing.T) {
	f := fluxHost(t)
	seed := writeSeed(t, sampleCluster+"  newerOption: true\n")
	if _, err := prepareFluxRetirement(f.root, machine.StorageStatus{}, f.state.clusterDoc, machine.ManifestSourceProven, seed); err != nil {
		t.Fatalf("an unrelated field in the unused seed blocked the proven document, %v", err)
	}
}
