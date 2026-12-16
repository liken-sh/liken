package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/hardware"
)

// watchDiskLinkEvents sends a burst through the watcher's filter and
// waits for the links to settle. A real netlink socket would stop the
// clock in the synctest bubble.
func watchDiskLinkEvents(t *testing.T) func(...hardware.Uevent) {
	t.Helper()
	signals := make(chan struct{}, 1)
	var match func(hardware.Uevent) bool
	saved := listenForDiskLinks
	t.Cleanup(func() { listenForDiskLinks = saved })
	listenForDiskLinks = func(_ context.Context, accept func(hardware.Uevent) bool) (<-chan struct{}, error) {
		match = accept
		return signals, nil
	}
	done := make(chan error, 1)
	go func() { done <- watchDiskLinks(t.Context()) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	synctest.Wait()
	return func(events ...hardware.Uevent) {
		if match == nil || slices.ContainsFunc(events, match) {
			signals <- struct{}{}
		}
		synctest.Wait()
		time.Sleep(diskLinksQuiet)
		synctest.Wait()
	}
}

func TestDiskLinksIgnoreVirtualNetworkEventsButFindADiskInTheSameBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sys, dev := fakeMachine(t)
		fakeInitiator(t)
		send := watchDiskLinkEvents(t)
		addDisk(t, sys, dev, "sda", 1<<30, nil)
		writeSysfs(t, sys, "sda/device/wwid", "naa.1234\n")

		nic := hardware.Uevent{Action: "add", Subsystem: "net", DevPath: "/devices/virtual/net/veth0"}
		queue := hardware.Uevent{Action: "remove", Subsystem: "queues", DevPath: "/devices/virtual/net/veth0/queues/rx-0"}
		send(nic, queue)
		if names := publishedNames(t, diskIDsDir); len(names) != 0 {
			t.Errorf("virtual network events triggered a disk walk and published %v", names)
		}

		send(nic, hardware.Uevent{Action: "add", Subsystem: "block", DevPath: "/devices/pci0000:00/block/sda"}, queue)
		if got := linkTarget(t, diskIDsDir, "wwn-0x1234"); got != "../../sda" {
			t.Errorf("got %q after the disk arrived, want ../../sda", got)
		}
		if err := os.RemoveAll(filepath.Join(sys, "sda")); err != nil {
			t.Fatal(err)
		}
		send(hardware.Uevent{Action: "remove", Subsystem: "scsi", DevPath: "/devices/pci0000:00/host1/target1:0:0/1:0:0:0"})
		if names := publishedNames(t, diskIDsDir); len(names) != 0 {
			t.Errorf("links left after removal: %v", names)
		}
	})
}

func formatDiskLinkPartition(t *testing.T, path, uuid string) string {
	t.Helper()
	if err := os.WriteFile(path, ext4DeviceWithUUID([]byte(uuid)), 0o644); err != nil {
		t.Fatal(err)
	}
	return filesystemUUID(path)
}

func TestDiskLinksRefreshAChangedUUIDOnTheNextMatchingEvent(t *testing.T) {
	cases := []struct {
		name, subsystem, path string
	}{
		{"iSCSI session", "iscsi_session", "/devices/platform/host1/session1/iscsi_session/session1"},
		{"virtual disk", "block", "/devices/virtual/block/dm-0"},
		{"physical interface", "net", "/devices/pci0000:00/0000:00:01.0/net/eth0"},
		{"physical queue", "queues", "/devices/pci0000:00/0000:00:01.0/net/eth0/queues/tx-0"},
		{"unknown subsystem", "", "/devices/virtual/net/veth0"},
		{"unknown path", "net", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sys, dev := fakeMachine(t)
				fakeInitiator(t)
				addDisk(t, sys, dev, "vda", 2<<30, nil)
				addPartition(t, sys, "vda", "vda1", "", 1<<20)
				path := filepath.Join(dev, "vda1")
				first := formatDiskLinkPartition(t, path, "0123456789abcdef")
				send := watchDiskLinkEvents(t)
				if target := linkTarget(t, diskUUIDsDir, first); target != "../../vda1" {
					t.Errorf("initial UUID points at %q, want ../../vda1", target)
				}

				next := formatDiskLinkPartition(t, path, "fedcba9876543210")
				send(hardware.Uevent{Action: "add", Subsystem: c.subsystem, DevPath: c.path})
				if names := publishedNames(t, diskUUIDsDir); !slices.Equal(names, []string{next}) {
					t.Errorf("got UUID links %v, want only %s", names, next)
				}
				if target := linkTarget(t, diskUUIDsDir, next); target != "../../vda1" {
					t.Errorf("replacement UUID points at %q, want ../../vda1", target)
				}
			})
		})
	}
}

func TestDiskLinksRetryAFailedWriteOnTheNextBlockChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sys, dev := fakeMachine(t)
		fakeInitiator(t)
		addDisk(t, sys, dev, "sda", 1<<30, nil)
		writeSysfs(t, sys, "sda/device/wwid", "naa.1234\n")
		diskIDsDir = filepath.Join(diskIDsDir, "by-id")
		if err := os.WriteFile(diskIDsDir, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		send := watchDiskLinkEvents(t)
		if err := os.Remove(diskIDsDir); err != nil {
			t.Fatal(err)
		}

		send(hardware.Uevent{Action: "change", Subsystem: "block", DevPath: "/devices/pci0000:00/block/sda"})
		if got := linkTarget(t, diskIDsDir, "wwn-0x1234"); got != "../../sda" {
			t.Errorf("the retried link points at %q, want ../../sda", got)
		}
	})
}
