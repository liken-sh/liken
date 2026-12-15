package main

// diskTransport looks only for a bus directory such as ata3 or nvme
// in the resolved path, so the fake device paths leave out the rest.

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeDisk creates a device directory and links sys/<name> to it, as
// the kernel links /sys/block. It returns the device directory.
func fakeDisk(t *testing.T, sys, name string, pathSegments ...string) string {
	t.Helper()
	devicesRoot := filepath.Join(t.TempDir(), "devices")
	deviceDir := filepath.Join(append([]string{devicesRoot}, pathSegments...)...)
	if err := os.MkdirAll(filepath.Join(deviceDir, "device"), 0o755); err != nil {
		t.Fatalf("creating the device directory: %v", err)
	}
	if err := os.Symlink(deviceDir, filepath.Join(sys, name)); err != nil {
		t.Fatalf("linking the disk into sys: %v", err)
	}
	return deviceDir
}

// writeSysfsBytes writes a binary attribute such as a VPD page.
func writeSysfsBytes(t *testing.T, dir, name string, value []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), value, 0o644); err != nil {
		t.Fatalf("writing the sysfs attribute %s: %v", name, err)
	}
}
