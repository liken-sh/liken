package main

// init lists the machine's disks from /sys/block itself, because a
// liken machine does not run udev.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

// sysBlock and devRoot are variables so that tests can point discovery
// at a fake machine in a temporary directory.
var (
	sysBlock = "/sys/block"
	devRoot  = "/dev"
)

// devicePath returns the /dev node of a disk, which has the same name
// as its /sys/block entry.
func devicePath(d machine.BlockDevice) string {
	return devRoot + "/" + d.Name
}

// discoverBlockDevices returns the machine's disks from /sys/block,
// leaving out virtual devices and the extra areas of an eMMC card.
func discoverBlockDevices() []machine.BlockDevice {
	disks, err := hardware.IdentifyBlockDevices(sysBlock)
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: reading %s: %v\n", sysBlock, err)
	}
	return disks
}

// sysfsString returns the first of the named attributes that exists,
// trimmed of whitespace and NUL bytes. SCSI pads a model with spaces,
// and a serial from a fixed-width buffer can be padded with NULs.
// strings.TrimSpace keeps NUL bytes, and a path with a NUL cannot be
// passed to the kernel, so a disk whose name had one would get no link.
func sysfsString(dir string, names ...string) string {
	for _, name := range names {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return strings.Trim(string(raw), "\x00 \t\n\r\v\f")
		}
	}
	return ""
}

// reportBlockDevices prints each attached disk for the world report.
func reportBlockDevices() {
	disks := discoverBlockDevices()
	if len(disks) == 0 {
		fmt.Println("liken: no disks attached")
		return
	}
	for _, d := range disks {
		details := []string{gib(d.SizeBytes)}
		if d.Model != "" {
			details = append(details, d.Model)
		}
		if d.Serial != "" {
			details = append(details, "serial "+d.Serial)
		}
		if len(d.StableNames) > 0 {
			details = append(details, d.StableNames[0])
		}
		fmt.Printf("liken: disk %s: %s\n", devicePath(d), strings.Join(details, ", "))
	}
}

// gib formats a byte count in GiB (2^30 bytes). A disk sold as 500 GB
// (decimal) shows as 465.7 GiB.
func gib(b uint64) string {
	return fmt.Sprintf("%.1f GiB", float64(b)/(1<<30))
}
