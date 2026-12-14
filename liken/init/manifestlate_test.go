package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func bootStateDisk(t *testing.T) (machine.ManifestStore, string) {
	t.Helper()
	store, _ := machineStateDisk(t)
	old := roleMounts[machine.MachineStateRole]
	t.Cleanup(func() { roleMounts[machine.MachineStateRole] = old })
	roleMounts[machine.MachineStateRole] = roleMount{path: manifestPeekPoint}
	setMachineStateWritable(t, false)
	writeSysfs(t, filepath.Join(sysBlock, "vda"), "size", "2097152")
	writeSysfs(t, filepath.Join(sysBlock, "vda", "vda1"), "size", "131072")
	disk := diskFile(t, claimedTable(claimedSectors), claimedSectors)
	if err := os.Link(disk.Name(), filepath.Join(devRoot, "vda")); err != nil {
		t.Fatal(err)
	}
	ext4Device(t, devRoot, "vda1", machine.MachineStateRole, 16384)
	fakeCmdline(t, "liken.machine=node-1")
	seed := writeFile(t, "node-1.yaml", stagedWithMachineState+"  network: {interfaces: [{name: eth1}]}\n")
	return store, filepath.Dir(seed)
}

func TestSettleStorageReadsTheDiskThatAttachedDuringTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, dir := bootStateDisk(t)
		proven := stagedWithMachineState + "  network: {interfaces: [{name: eth0}]}\n"
		if err := store.WriteProven([]byte(proven)); err != nil {
			t.Fatal(err)
		}
		disk := filepath.Join(sysBlock, "vda")
		hidden := filepath.Join(t.TempDir(), "vda")
		if err := os.Rename(disk, hidden); err != nil {
			t.Fatal(err)
		}
		events := fakeBlockUevents(t)
		go func() {
			synctest.Wait()
			if err := os.Rename(hidden, disk); err != nil {
				t.Error(err)
			}
			events.wake()
		}()

		choice, _, boot, err := settleStorage(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := machine.MachineManifests(manifestPeekPoint).LoadProven(); err != nil || string(got) != proven {
			t.Errorf("reopened proven manifest = %q, %v, want the disk's original bytes", got, err)
		}
		if choice.source != machine.ManifestSourceProven || string(choice.raw) != proven || boot.ManifestHash != machine.ManifestHash([]byte(proven)) {
			t.Errorf("selected %s (%s), want the proven manifest from the late disk", choice.source, boot.ManifestHash)
		}
	})
}

func TestSettleStoragePreservesCorruptProvenBytesDuringSeedFallback(t *testing.T) {
	store, dir := bootStateDisk(t)
	if err := store.WriteProven([]byte("kind: [")); err != nil {
		t.Fatal(err)
	}
	choice, _, boot, err := settleStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if choice.source != machine.ManifestSourceSeed || boot.ManifestSource != machine.ManifestSourceSeed {
		t.Errorf("selected %s and recorded %s, want Seed for both", choice.source, boot.ManifestSource)
	}
	if got, err := store.LoadProven(); err != nil || string(got) != "kind: [" {
		t.Errorf("proven after fallback = %q, %v, want the original bytes", got, err)
	}
}

func TestSettleManifestsNeverReplacesProvenWithASeed(t *testing.T) {
	for _, previous := range []string{provenNode1, "kind: [", ""} {
		t.Run(previous, func(t *testing.T) {
			store := machine.MachineManifests(t.TempDir())
			if err := store.WriteProven([]byte(previous)); err != nil {
				t.Fatal(err)
			}
			status := machine.AllRolesInMemory()
			status.MachineState.Backing = machine.BackingPartition
			boot := machine.BootStatus{ManifestSource: machine.ManifestSourceSeed}
			choice := &manifestChoice{source: machine.ManifestSourceSeed, raw: []byte(stagedWithMachineState)}
			settleManifests(store, choice, status, &boot)
			if got, err := store.LoadProven(); err != nil || string(got) != previous || boot.ManifestSource != machine.ManifestSourceSeed {
				t.Errorf("proven = %q, %v, boot source = %s, want %q and Seed", got, err, boot.ManifestSource, previous)
			}
		})
	}
}

func TestSettleStorageUsesOneDeadlineForAMissingSeedDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeMachine(t)
		fakeBlockUevents(t)
		fakeCmdline(t, "liken.machine=node-1")
		seed := writeFile(t, "node-1.yaml", stagedWithMachineState)
		start := time.Now()
		_, _, _, err := settleStorage(filepath.Dir(seed))
		if elapsed := time.Since(start); err == nil || elapsed != declaredDiskDeadline {
			t.Errorf("settlement returned %v after %s, want a missing disk after %s", err, elapsed, declaredDiskDeadline)
		}
	})
}

func TestSeedCannotClaimADiskAfterMachineStateAppears(t *testing.T) {
	sys, dev := fakeMachine(t)
	addDisk(t, sys, dev, "vda", 1<<30, nil)
	addPartition(t, sys, "vda", "vda1", "liken:machineState", 64<<20)
	addDisk(t, sys, dev, "vdb", 1<<30, make([]byte, 2048))
	roles := []machine.DeclaredRole{declared(machine.ClusterStateRole, filepath.Join(dev, "vdb"), "")}
	_, err := reconcileAttachedStorage(roles, &manifestCandidates{})
	if err == nil || !strings.Contains(err.Error(), "machineState") {
		t.Errorf("seed returned %v, want a refusal naming machineState", err)
	}
	if info, err := os.Stat(filepath.Join(dev, "vdb")); err != nil || info.Size() != 2048 {
		t.Errorf("seed changed vdb before checking machineState: %v, %v", info, err)
	}
}
