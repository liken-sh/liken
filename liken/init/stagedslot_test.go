package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

// slotHoldingRelease writes a release's artifacts and then its
// document to a temporary directory, in the order the operator's
// fetcher writes them, and makes that directory the mount of the
// given slot. It returns the directory and the digest of the
// document, which is the digest that a staged record names.
func slotHoldingRelease(t *testing.T, slot, version string) (string, string) {
	t.Helper()
	mount := t.TempDir()
	document := "apiVersion: liken.sh/v1alpha1\nkind: Release\nmetadata:\n  name: " + version + "\nartifacts:\n"
	for _, name := range []string{"vmlinuz", "liken.cpio"} {
		contents := releaseArtifact(name, version)
		if err := os.WriteFile(filepath.Join(mount, name), contents, 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
		sum := sha256.Sum256(contents)
		document += fmt.Sprintf("  - name: %s\n    sha256: %s\n    size: %d\n", name, hex.EncodeToString(sum[:]), len(contents))
	}
	layer := []byte("the deployment layer")
	digest := sha256.Sum256(layer)
	writeSysfsBytes(t, mount, machine.LayerName, layer)
	writeSysfsBytes(t, mount, machine.LayerSidecarName, machine.FormatLayerSidecar(hex.EncodeToString(digest[:])))
	if err := os.WriteFile(filepath.Join(mount, "release.yaml"), []byte(document), 0o644); err != nil {
		t.Fatalf("writing release.yaml: %v", err)
	}

	role := map[string]machine.StorageRoleName{"A": machine.SystemARole, "B": machine.SystemBRole}[slot]
	old := roleMounts[role]
	rm := old
	rm.path = mount
	roleMounts[role] = rm
	t.Cleanup(func() { roleMounts[role] = old })

	sum := sha256.Sum256([]byte(document))
	return mount, "sha256:" + hex.EncodeToString(sum[:])
}

func releaseArtifact(name, version string) []byte {
	return []byte("pretend " + name + " " + version)
}

// armProvingBoot arms a trial boot only when the slot holds exactly
// the release that its staged record names.
func TestArmProvingBootChecksTheSlotAgainstTheRecord(t *testing.T) {
	cases := []struct {
		name  string
		slot  func(t *testing.T, mount string)
		armed bool
	}{
		{name: "the slot holds the staged release", slot: func(*testing.T, string) {}, armed: true},
		{name: "another release's document", slot: func(t *testing.T, mount string) {
			other, _ := slotHoldingRelease(t, "A", "0.3.0")
			if err := copyFile(filepath.Join(other, "release.yaml"), filepath.Join(mount, "release.yaml"), 0o644); err != nil {
				t.Fatalf("copying the other release's document: %v", err)
			}
		}},
		{name: "the document of the release beside another release's kernel", slot: func(t *testing.T, mount string) {
			if err := os.WriteFile(filepath.Join(mount, "vmlinuz"), releaseArtifact("vmlinuz", "0.3.0"), 0o644); err != nil {
				t.Fatalf("writing the other release's kernel: %v", err)
			}
		}},
		{name: "no document, in the middle of a download", slot: func(t *testing.T, mount string) {
			os.Remove(filepath.Join(mount, "release.yaml"))
		}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			root := t.TempDir()
			provenRelease(t, root, "0.1.0", "A")
			stagedRelease(t, root, "0.2.0", "B")
			one.slot(t, slotMountPath("B"))
			dir := slotFirmware(t, 0x0002, 0x0003)

			armProvingBoot(efiActuator{dir: dir}, root, "A")

			attempted, _ := machine.SystemReleases(root).LoadAttempted()
			_, err := readEFIVar(dir, "BootNext")
			if armed := attempted != "" && err == nil; armed != one.armed {
				t.Errorf("armed = %v (marker %q, BootNext %v), want %v", armed, attempted, err, one.armed)
			}
		})
	}
}

func TestTheTrialWaitsForTheTargetSlotToReachDisk(t *testing.T) {
	for _, firmware := range []string{"UEFI", "BIOS"} {
		t.Run(firmware, func(t *testing.T) {
			d := stageB(t, firmware)
			saved := flushTrialSlot
			t.Cleanup(func() { flushTrialSlot = saved })
			var flushed string
			flushTrialSlot = func(mount string) error {
				flushed = mount
				d.checkStore(t, d.a, d.b, "")
				d.checkBoot(t, "A", "A")
				return os.ErrPermission
			}
			armProvingBoot(d.actuator(), d.root, "A")
			if want := slotMountPath("B"); flushed != want {
				t.Errorf("flushed %q, want the staged slot at %q", flushed, want)
			}
			d.checkStore(t, d.a, d.b, "")
			d.checkBoot(t, "A", "A")
		})
	}
}

func TestTheTrialRequiresTheDeploymentLayerAndItsSidecar(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		damage     func(string) error
	}{
		{"missing layer", machine.LayerName, os.Remove},
		{"truncated layer", machine.LayerName, func(path string) error { return os.Truncate(path, 2) }},
		{"missing sidecar", machine.LayerSidecarName, os.Remove},
		{"truncated sidecar", machine.LayerSidecarName, func(path string) error { return os.Truncate(path, 2) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := stageB(t, "UEFI")
			if err := tc.damage(filepath.Join(slotMountPath("B"), tc.file)); err != nil {
				t.Fatal(err)
			}
			armProvingBoot(d.actuator(), d.root, "A")
			d.checkStore(t, d.a, d.b, "")
			d.checkBoot(t, "A", "A")
		})
	}
}
