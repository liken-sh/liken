package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

const transferredSeed = sampleCluster + `  fluxSyncTransfer:
    id: 00112233-4455-6677-8899-aabbccddeeff
    machines: {node-1: uid-1}
    sourceUID: source
    syncUID: sync
`

func markFluxRelease(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "release.yaml")
	raw := readFile(t, path)
	writeTreeFile(t, path, strings.Replace(raw, "metadata:\n", "metadata:\n  annotations:\n    liken.sh/flux-sync-protocol: \"1\"\n", 1))
}

func TestFluxTransferFreshInstallPopulatesBothSlotsBeforeFirstBoot(t *testing.T) {
	for _, firmware := range []string{"UEFI", "BIOS"} {
		t.Run(firmware, func(t *testing.T) {
			var storage machine.StorageStatus
			switch firmware {
			case "UEFI":
				installedDisk(t)
				fakeFirmware(t, nil)
				storage = installStorage()
			case "BIOS":
				installedBIOSDisk(t)
				fakeBIOSFirmware(t)
				fakeBootHomeMount(t)
				storage = biosInstallStorage()
			}
			storage.MachineState.Backing = machine.BackingPartition
			markFluxRelease(t, fakePayload(t))
			fakeSlotAMount(t)
			slotB := fakeRoleMountPath(t, machine.SystemBRole)
			if err := os.MkdirAll(slotB, 0o755); err != nil {
				t.Fatal(err)
			}
			fakeCmdline(t, "rdinit=/liken liken.install liken.reinstall\n")
			path := writeSeed(t, transferredSeed)
			transfer, err := checkSeedCluster(path)
			if err != nil || transfer == nil {
				t.Fatalf("reading seed transfer, %v, %v", transfer, err)
			}
			if slot, err := installToDisk("node-2", storage, transfer); err != nil || slot != "A" {
				t.Fatalf("installed slot %q, %v", slot, err)
			}
			for _, slot := range []string{"A", "B"} {
				mount := slotMountPath(slot)
				if err := verifySlotContents(mount); err != nil {
					t.Fatalf("slot %s after install, %v", slot, err)
				}
				if _, err := os.Stat(filepath.Join(mount, machine.LayerSidecarName)); err != nil {
					t.Fatal(err)
				}
			}
			root := t.TempDir()
			var boot machine.BootStatus
			doc, _, err := chooseCluster(root, path, true, &boot)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepareFluxRetirement(root, storage, doc, boot.ClusterManifestSource, path); err != nil {
				t.Fatal(err)
			}
			requireFluxMarker(t, root)
		})
	}
}

func TestFluxTransferPreflightRefusesBeforeWiping(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"incompatible release", "    machineState: {device: /dev/disk/by-id/virtio-vda}\n", "release"},
		{"memory state", "", "machineState"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, dev := reinstallMachine(t, tc.extra)
			if tc.name == "memory state" {
				markFluxRelease(t, releasePayloadDir)
			}
			_, err := prepareBoot(installBoot, writeSeed(t, transferredSeed), dir)
			wantIntact(t, dev, "vda")
			wantIntact(t, dev, "vdb")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight returned %v, want %q", err, tc.want)
			}
		})
	}
}
