package main

// Tests for resolving a declared disk before the reinstall wipe opens
// it. They use the fake sysfs fixtures of resolve_test.go, because
// awaitDevice calls resolveDeclaredDisk.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func TestAwaitDeviceResolvesAStableNameToItsKernelNode(t *testing.T) {
	sys, dev := fakeMachine(t)
	dir := fakeDisk(t, sys, "sda", "pci0000:00", "0000:00:1f.2", "ata3", "host2",
		"target2:0:0", "2:0:0:0", "block", "sda")
	writeSysfs(t, filepath.Join(dir, "device"), "wwid", "naa.5002538d40a45c88\n")

	node, err := awaitDevice("/dev/disk/by-id/wwn-0x5002538d40a45c88")
	if err != nil {
		t.Fatalf("resolving the stable name: %v", err)
	}
	if want := filepath.Join(dev, "sda"); node != want {
		t.Errorf("awaitDevice = %q, want %q", node, want)
	}
}

func TestAwaitDeviceAmbiguousNameRefusesWithoutWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Two disks have the same WWN, as a cloned disk or one moved
		// from another machine would. A disk that attaches later cannot
		// remove the match, so the wait must fail at once and not run
		// to its deadline.
		sys, _ := fakeMachine(t)
		for _, name := range []string{"sda", "sdb"} {
			dir := fakeDisk(t, sys, name, "pci0000:00", "0000:00:1f.2", "ata3", "host2",
				"target2:0:0", "2:0:0:0", "block", name)
			writeSysfs(t, filepath.Join(dir, "device"), "wwid", "naa.5002538d40a45c88\n")
		}

		start := time.Now()
		_, err := awaitDevice("/dev/disk/by-id/wwn-0x5002538d40a45c88")
		if elapsed := time.Since(start); elapsed != 0 {
			t.Errorf("the wait for an ambiguous name took %s, want it to end at once", elapsed)
		}
		if err == nil || !strings.Contains(err.Error(), "refusing to guess") {
			t.Errorf("the error is %v, want one that reports the ambiguity", err)
		}
	})
}

func TestAwaitDeviceReportsTheDeclaredNameAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeMachine(t) // a machine with no disks at all

		start := time.Now()
		_, err := awaitDevice("/dev/disk/by-id/wwn-0xdeadbeef")
		if elapsed := time.Since(start); elapsed != declaredDiskDeadline {
			t.Errorf("the wait gave up after %s, want the deadline, %s", elapsed, declaredDiskDeadline)
		}
		if err == nil || !strings.Contains(err.Error(), "/dev/disk/by-id/wwn-0xdeadbeef") {
			t.Errorf("the error is %v, want it to name the declared disk", err)
		}
	})
}

func reinstallMachine(t *testing.T, extra string) (seed, dev string) {
	t.Helper()
	sys, dev := fakeMachine(t)
	for _, name := range []string{"vda", "vdb"} {
		dir := fakeDisk(t, sys, name, "virtio2", "block", name)
		writeSysfs(t, dir, "serial", name)
		writeSysfs(t, dir, "size", "524288")
		writeSysfs(t, dev, name, "keep")
	}
	fakeCmdline(t, "liken.reinstall liken.machine=node-1")
	fakeFirmware(t, nil)
	fakePayload(t)
	path := writeFile(t, "node-1.yaml", `kind: Machine
metadata: {name: node-1}
spec:
  storage:
    systemA: {device: /dev/disk/by-id/virtio-vda, size: 64Mi}
    systemB: {device: /dev/disk/by-id/virtio-vdb}
`+strings.ReplaceAll(extra, "$dev", dev))
	return filepath.Dir(path), dev
}

func wantIntact(t *testing.T, dev, name string) {
	t.Helper()
	if got := readFile(t, filepath.Join(dev, name)); got != "keep" {
		t.Errorf("%s contains %d bytes, want only the original marker", name, len(got))
	}
}

func TestReinstallChecksEveryDiskBeforeWiping(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"two aliases for a disk", "    machineState: {device: $dev/vdb}", "both omit"},
		{"missing disk", "    machineState: {device: /dev/disk/by-id/virtio-missing}", "virtio-missing"},
		{"invalid spec", "    machineState: {device: /dev/disk/by-id/virtio-vda, size: 0Gi}", "machineState"},
		{"oversized layout", "    machineState: {device: /dev/disk/by-id/virtio-vdb, size: 1Gi}", "too small"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				seed, dev := reinstallMachine(t, tc.extra)
				_, err := reclaimManifestDisks(seed, nil)
				wantIntact(t, dev, "vda")
				wantIntact(t, dev, "vdb")
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("reinstall returned %v, want an error naming %q", err, tc.want)
				}
			})
		})
	}
}

func TestReinstallChecksThePayloadBeforeWiping(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{"release.yaml", "release"},
		{"vmlinuz", "vmlinuz"},
		{machine.LayerName, "layer"},
		{machine.LayerSidecarName, "sidecar"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			seed, dev := reinstallMachine(t, "")
			writeSysfs(t, releasePayloadDir, tc.file, "corrupt")
			_, err := reclaimManifestDisks(seed, nil)
			wantIntact(t, dev, "vda")
			wantIntact(t, dev, "vdb")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("reinstall returned %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

func TestReinstallStopsWhenTheKernelCannotRereadTheFirstTable(t *testing.T) {
	seed, dev := reinstallMachine(t, "")
	_, err := reclaimManifestDisks(seed, nil)
	wantIntact(t, dev, "vdb")
	if err == nil || !strings.Contains(err.Error(), "re-reading") || !strings.Contains(err.Error(), "changed disks: /dev/disk/by-id/virtio-vda") {
		t.Errorf("reinstall returned %v, want a reread error naming vda as changed", err)
	}
}

func TestReinstallOpensEveryDiskBeforeWiping(t *testing.T) {
	seed, dev := reinstallMachine(t, "")
	if err := os.Remove(filepath.Join(dev, "vdb")); err != nil {
		t.Fatal(err)
	}
	_, err := reclaimManifestDisks(seed, nil)
	wantIntact(t, dev, "vda")
	if err == nil || !strings.Contains(err.Error(), "vdb") {
		t.Errorf("reinstall returned %v, want an error opening vdb", err)
	}
}

func TestReinstallStopsOnAWriteErrorAfterOneDiskChanged(t *testing.T) {
	_, dev := reinstallMachine(t, "")
	writeSysfs(t, dev, "vdc", "keep")
	open := func(name string, mode int) *os.File {
		f, err := os.OpenFile(filepath.Join(dev, name), mode, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	targets := []wipeTarget{
		{"vda", open("vda", os.O_RDWR), 2 * wipeRegion},
		{"vdb", open("vdb", os.O_RDONLY), 2 * wipeRegion},
		{"vdc", open("vdc", os.O_RDWR), 2 * wipeRegion},
	}
	err := wipeDisks(targets, func(*os.File) error { return nil })
	wantIntact(t, dev, "vdb")
	wantIntact(t, dev, "vdc")
	if err == nil || !strings.Contains(err.Error(), "changed disks: vda") || !strings.Contains(err.Error(), "blanking vdb") {
		t.Errorf("reinstall returned %v, want a write error on vdb after vda changed", err)
	}
}

func TestReinstallRefusesAPayloadThatWillNotFitOnSlotA(t *testing.T) {
	seed, dev := reinstallMachine(t, "")
	layer := filepath.Join(releasePayloadDir, machine.LayerName)
	if err := os.Truncate(layer, 63<<20); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(layer)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	digest, err := machine.DigestLayer(f)
	if err != nil {
		t.Fatal(err)
	}
	writeSysfsBytes(t, releasePayloadDir, machine.LayerSidecarName, machine.FormatLayerSidecar(digest))
	_, err = reclaimManifestDisks(seed, nil)
	wantIntact(t, dev, "vda")
	wantIntact(t, dev, "vdb")
	if err == nil || !strings.Contains(err.Error(), "slot A") {
		t.Errorf("reinstall returned %v, want an error naming slot A", err)
	}
}

func TestReinstallRechecksNamesAfterWaitingForAnotherDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		seed, dev := reinstallMachine(t, "")
		writeSysfs(t, filepath.Join(sysBlock, "vdb"), "serial", "other")
		events := fakeBlockUevents(t)
		done := make(chan error, 1)
		go func() { _, err := reclaimManifestDisks(seed, nil); done <- err }()
		synctest.Wait()
		writeSysfs(t, filepath.Join(sysBlock, "vda"), "serial", "replacement")
		writeSysfs(t, filepath.Join(sysBlock, "vdb"), "serial", "vdb")
		events.wake()
		err := <-done
		wantIntact(t, dev, "vda")
		wantIntact(t, dev, "vdb")
		if err == nil || !strings.Contains(err.Error(), "virtio-vda") {
			t.Errorf("reinstall returned %v, want an error naming the missing virtio-vda disk", err)
		}
	})
}

func TestReinstallRejectsAnExistingRoleOutsideTheDeclaredDisks(t *testing.T) {
	for _, role := range []string{"machineState", "systemA", "biosBoot"} {
		t.Run(role, func(t *testing.T) {
			seed, dev := reinstallMachine(t, "")
			addDisk(t, sysBlock, dev, "vdc", 1<<30, []byte("keep"))
			addPartition(t, sysBlock, "vdc", "vdc1", "liken:"+role, 64<<20)
			_, err := reclaimManifestDisks(seed, nil)
			wantIntact(t, dev, "vda")
			wantIntact(t, dev, "vdb")
			wantIntact(t, dev, "vdc")
			if err == nil || !strings.Contains(err.Error(), role) || !strings.Contains(err.Error(), "vdc") {
				t.Errorf("reinstall returned %v, want an error naming %s on vdc", err, role)
			}
		})
	}
}

func TestReinstallChecksGRUBFitsItsPartition(t *testing.T) {
	seed, dev := reinstallMachine(t, `    biosBoot: {device: $dev/vda, size: 1Ki}
    bootHome: {device: $dev/vda, size: 64Mi}`)
	fakeBIOSFirmware(t)
	_, err := reclaimManifestDisks(seed, nil)
	wantIntact(t, dev, "vda")
	wantIntact(t, dev, "vdb")
	if err == nil || !strings.Contains(err.Error(), "grub-core.img") {
		t.Errorf("reinstall returned %v, want an error naming the oversized GRUB image", err)
	}
}

func TestInstallRefusesConflictingLabelsAfterTheWipe(t *testing.T) {
	for _, role := range []string{"systemA", "biosBoot"} {
		t.Run(role, func(t *testing.T) {
			dir, dev := reinstallMachine(t, "")
			seed, err := loadSeed(dir, "node-1")
			if err != nil {
				t.Fatal(err)
			}
			addDisk(t, sysBlock, dev, "vdc", 1<<30, []byte("keep"))
			addPartition(t, sysBlock, "vdc", "vdc1", "liken:"+role, 64<<20)
			_, err = settleInstall(seed)
			wantIntact(t, dev, "vda")
			wantIntact(t, dev, "vdb")
			if err == nil || !strings.Contains(err.Error(), role) {
				t.Errorf("install returned %v, want a refusal naming %s", err, role)
			}
		})
	}
}
