package hardware

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

func liveDisk(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, name)
	for _, d := range []string{"device", "queue"} {
		if err := os.MkdirAll(filepath.Join(path, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSysfs(t, path, "size", "2048\n")
	writeSysfs(t, path, "queue/max_sectors_kb", "256\n")
	writeSysfs(t, path, "queue/max_hw_sectors_kb", "32767\n")
	return path
}

func writeSysfs(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLiveDisksReadTheQueueAndStableNamesWithoutDev(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(t.TempDir(), "devices", "pci0000:00", "0000:00:08.0", "virtio2", "block")
	disk := liveDisk(t, dir, "vda")
	writeSysfs(t, disk, "serial", "lab\x00\n")
	writeSysfs(t, disk, "device/model", " padded  \n")
	if err := os.Symlink(disk, filepath.Join(root, "vda")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "loop0"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := DiscoverBlockDevices(root)
	want := []machine.BlockDevice{{Name: "vda", Model: "padded", Serial: "lab", SizeBytes: 1 << 20, MaxRequestSize: "256Ki", MaxHardwareRequestSize: "32767Ki", StableNames: []string{"/dev/disk/by-id/virtio-lab", "/dev/disk/by-path/pci-0000:00:08.0"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got disks %+v and error %v, want %+v", got, err, want)
	}
}

func TestLiveDisksCannotConfirmRemovalAfterAPartialRead(t *testing.T) {
	for _, tc := range []struct{ name, path, data string }{
		{"malformed size", "size", "bad"},
		{"overflowing size", "size", "18446744073709551615"},
		{"malformed limit", "queue/max_sectors_kb", "bad"},
		{"malformed hardware limit", "queue/max_hw_sectors_kb", "bad"},
		{"unreadable serial", "serial", ""},
		{"unreadable ID", "device/wwid", ""},
		{"unreadable ATA page", "device/vpd_pg80", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			liveDisk(t, root, "sda")
			disk := liveDisk(t, root, "sdb")
			if tc.data != "" {
				writeSysfs(t, disk, tc.path, tc.data)
			} else if err := os.Mkdir(filepath.Join(disk, tc.path), 0o755); err != nil {
				t.Fatal(err)
			}
			if got, err := DiscoverBlockDevices(root); err == nil {
				t.Errorf("accepted partial disk list %+v", got)
			}
		})
	}
}

func TestOnlyACompleteBlockWalkCanReportNoDisks(t *testing.T) {
	root := t.TempDir()
	block := filepath.Join(root, "block")
	if _, err := DiscoverBlockDevices(block); err == nil {
		t.Error("accepted a missing /sys/block")
	}
	if err := os.Mkdir(block, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := DiscoverBlockDevices(block); len(got) > 0 || err != nil {
		t.Errorf("got %+v and error %v for an empty /sys/block", got, err)
	}
	if err := os.Symlink("missing", filepath.Join(block, "sda")); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscoverBlockDevices(block); err == nil {
		t.Error("accepted a broken disk link as an empty /sys/block")
	}
}

func TestLiveDisksSkipEMMCHardwareAreas(t *testing.T) {
	root := t.TempDir()
	data := liveDisk(t, root, "mmcblk0")
	if err := os.MkdirAll(filepath.Join(data, "device", "subsystem"), 0o755); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(t.TempDir(), "class", "block")
	if err := os.MkdirAll(block, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"boot0", "boot1", "gp0", "rpmb"} {
		area := filepath.Join(root, "mmcblk0"+name, "device")
		if err := os.MkdirAll(area, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(block, filepath.Join(area, "subsystem")); err != nil {
			t.Fatal(err)
		}
	}
	got, err := DiscoverBlockDevices(root)
	if err != nil || len(got) != 1 || got[0].Name != "mmcblk0" {
		t.Errorf("got disks %+v and error %v, want only the data area", got, err)
	}
}

func TestLiveDisksRejectBrokenDeviceLinks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		create func(string) error
	}{
		{"missing target", func(path string) error { return os.Symlink("missing", path) }},
		{"wrong kind", func(path string) error { return os.WriteFile(path, nil, 0o644) }},
		{"unknown eMMC area", func(path string) error { return os.Mkdir(path, 0o755) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			disk := filepath.Join(root, "mmcblk0boot0")
			if err := os.Mkdir(disk, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := tc.create(filepath.Join(disk, "device")); err != nil {
				t.Fatal(err)
			}
			if got, err := DiscoverBlockDevices(root); err == nil || len(got) != 0 {
				t.Errorf("got disks %+v and error %v, want no disks and an error", got, err)
			}
		})
	}
}

func TestUSBStableNameNeedsTheDeviceAndItsIdentity(t *testing.T) {
	root := t.TempDir()
	dir := liveDisk(t, filepath.Join(root, "usb1", "1-2"), "sda")
	var w sysfsWalk
	if got := w.usbIDName(dir); got != "" {
		t.Errorf("got %q without a USB device", got)
	}
	device := filepath.Dir(dir)
	writeSysfs(t, device, "idVendor", "1234")
	if got := w.usbIDName(dir); got != "" {
		t.Errorf("got %q without a serial", got)
	}
	writeSysfs(t, device, "manufacturer", "QEMU")
	writeSysfs(t, device, "product", "USB")
	writeSysfs(t, device, "serial", "lab")
	if got := w.usbIDName(dir); got != "usb-QEMU_USB_lab-0:0" {
		t.Errorf("got %q, want the default LUN", got)
	}
}

// Opening a socket through procfs returns ENXIO, as does reading
// a SCSI serial or WWID when the drive lacks the corresponding VPD.
func noSCSIIdentity(t *testing.T, dir, attribute string) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fds[0]); unix.Close(fds[1]) })
	path := filepath.Join(dir, attribute)
	if err := os.Symlink(fmt.Sprintf("/proc/self/fd/%d", fds[0]), path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !errors.Is(err, unix.ENXIO) {
		t.Fatalf("reading %s returned %v, want ENXIO", path, err)
	}
}

func TestAnOpticalDriveWithoutVPDStillReportsItsSize(t *testing.T) {
	root := t.TempDir()
	dir := liveDisk(t, root, "sr0")
	scsi := filepath.Join(t.TempDir(), "bus/scsi")
	if err := os.MkdirAll(scsi, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(scsi, filepath.Join(dir, "device/subsystem")); err != nil {
		t.Fatal(err)
	}
	noSCSIIdentity(t, dir, "device/serial")
	noSCSIIdentity(t, dir, "device/wwid")
	got, err := DiscoverBlockDevices(root)
	if err != nil || len(got) != 1 || got[0].Serial != "" || got[0].SizeBytes != 1<<20 {
		t.Errorf("got disks %+v and error %v, want sr0 with no serial and 1 MiB", got, err)
	}
}

func TestENXIOWithoutASCSIDeviceDoesNotConfirmAMissingSerial(t *testing.T) {
	root := t.TempDir()
	dir := liveDisk(t, root, "sda")
	noSCSIIdentity(t, dir, "device/serial")
	if _, err := DiscoverBlockDevices(root); !errors.Is(err, unix.ENXIO) {
		t.Errorf("got %v after failing to read a serial, want ENXIO", err)
	}
}
