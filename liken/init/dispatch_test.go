package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlainInstallRefusesBeforeReadingTheClusterOrChangingDisks(t *testing.T) {
	seed, dev := reinstallMachine(t, "")
	fakeCmdline(t, "liken.install liken.attended liken.machine=node-1")

	_, err := prepareBoot(chooseBootPath(), writeSeed(t, "kind: ["), seed)

	wantIntact(t, dev, "vda")
	wantIntact(t, dev, "vdb")
	if err == nil || !strings.Contains(err.Error(), "liken.install") || !strings.Contains(err.Error(), "wipe and install") {
		t.Errorf("boot returned %v, want directions for replacing the plain install command", err)
	}
}

func TestInstallerRejectsTheWrongMachineBeforeChangingDisks(t *testing.T) {
	seed, dev := reinstallMachine(t, "")
	writeSysfs(t, seed, "node-2.yaml", readFile(t, filepath.Join(seed, "node-1.yaml")))
	fakeCmdline(t, "liken.install liken.reinstall liken.machine=node-2")

	_, err := prepareBoot(chooseBootPath(), writeSeed(t, sampleCluster), seed)

	wantIntact(t, dev, "vda")
	wantIntact(t, dev, "vdb")
	if !errors.Is(err, errIdentity) || !strings.Contains(err.Error(), "node-2") || !strings.Contains(err.Error(), "node-1") {
		t.Errorf("boot returned %v, want an identity error naming both machines", err)
	}
}

func TestInstallerRejectsABadClusterBeforeChangingDisks(t *testing.T) {
	for _, flag := range []string{"liken.install liken.reinstall", "liken.reinstall"} {
		t.Run(flag, func(t *testing.T) {
			seed, dev := reinstallMachine(t, "")
			fakeCmdline(t, flag+" liken.machine=node-1")

			_, err := prepareBoot(chooseBootPath(), writeSeed(t, "kind: ["), seed)

			wantIntact(t, dev, "vda")
			wantIntact(t, dev, "vdb")
			if !errors.Is(err, errIdentity) {
				t.Errorf("boot returned %v, want an identity error", err)
			}
		})
	}
}

func TestFailedInstallAsksToCheckTheDisksBeforeRetrying(t *testing.T) {
	fakeMachine(t)
	fakeCmdline(t, "liken.install liken.reinstall liken.attended")
	console := fakeConsole(t)
	logs := fakeLogStream(t)

	showInstallResult("", errors.New("writing slot A failed"))

	if got := logs(); !strings.Contains(got, "writing slot A failed") || !strings.Contains(got, "Check the disks before trying again") {
		t.Errorf("install log %q, want the failure and recovery instructions", got)
	}
	if got := console(); !strings.Contains(got, "press Enter to power off") {
		t.Errorf("installer prompt %q, want the power-off prompt", got)
	}
}

func TestSettleBootRecordsTheRunningSlot(t *testing.T) {
	fakeMachine(t)
	fakeCmdline(t, "liken.machine=node-2 liken.slot=B")
	dir := t.TempDir()
	writeSysfs(t, dir, "node-2.yaml", "kind: Machine\nmetadata: {name: node-2}\n")

	settled, err := settleBoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := settled.choice.m.Metadata.Name; got != "node-2" {
		t.Errorf("running machine = %q, want node-2", got)
	}
	if got := settled.boot.Slot; got != "B" {
		t.Errorf("running slot = %q, want B", got)
	}
}

func TestReinstallBootStopsWhenTheDiskCheckFails(t *testing.T) {
	seed, dev := reinstallMachine(t, "    machineState: {device: /dev/disk/by-id/virtio-vdb, size: 1Gi}")
	_, err := prepareBoot(chooseBootPath(), writeSeed(t, sampleCluster), seed)

	wantIntact(t, dev, "vda")
	wantIntact(t, dev, "vdb")
	if err == nil || !strings.Contains(err.Error(), "too small") {
		t.Errorf("boot returned %v, want the disk size error", err)
	}
}

func TestLateDiskCannotChooseTheInstallIdentity(t *testing.T) {
	store, mounts := machineStateDisk(t)
	if err := store.WriteProven([]byte("kind: Machine\nmetadata: {name: node-2}\n")); err != nil {
		t.Fatal(err)
	}
	fakeCmdline(t, "liken.install liken.reinstall liken.machine=node-1")
	path := writeFile(t, "node-1.yaml", provenNode1+"spec:\n  storage:\n    systemA: {device: /dev/vdb}\n    systemB: {device: /dev/vdc}\n")
	seed, err := loadSeed(filepath.Dir(path), "node-1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = settleInstall(seed)
	if err == nil || !strings.Contains(err.Error(), "machineState") {
		t.Errorf("install returned %v, want a refusal naming the late machineState", err)
	}
	if len(mounts.flags) > 0 {
		t.Error("the installer mounted an undeclared state disk")
	}
}
