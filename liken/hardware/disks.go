package hardware

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

// DiscoverBlockDevices reads /sys/block. Init can still describe the
// disks it found on a partial walk. Only a complete walk can establish
// that a name is unique or a disk is gone.
func DiscoverBlockDevices(sysBlock string) ([]machine.BlockDevice, error) {
	var measurements sysfsWalk
	disks, err := readBlockDevices(sysBlock, &measurements)
	return disks, errors.Join(err, measurements.err)
}

// IdentifyBlockDevices reports failures that could hide a second
// match for a stable name. A disk can be identified at boot before
// the kernel exposes its queue. A missing size stays zero so that
// the installer cannot plan any partitions on that disk.
func IdentifyBlockDevices(sysBlock string) ([]machine.BlockDevice, error) {
	return readBlockDevices(sysBlock, new(sysfsWalk))
}

func readBlockDevices(sysBlock string, measurements *sysfsWalk) ([]machine.BlockDevice, error) {
	entries, err := os.ReadDir(sysBlock)
	if err != nil {
		return nil, err
	}
	var disks []machine.BlockDevice
	var w sysfsWalk
	for _, entry := range entries {
		name := entry.Name()
		dir, err := filepath.EvalSymlinks(filepath.Join(sysBlock, name))
		if err != nil {
			w.fail(err)
			continue
		}
		if !w.physicalDisk(dir) {
			continue
		}
		d := machine.BlockDevice{Name: name}
		// The kernel counts 512-byte sectors regardless of the disk's
		// physical sector size.
		size := measurements.attr(dir, "size")
		sectors, err := strconv.ParseUint(size, 10, 64)
		if err != nil || sectors > math.MaxUint64/512 {
			measurements.fail(fmt.Errorf("%s has invalid size %q in sectors", dir, size))
		} else {
			d.SizeBytes = sectors * 512
		}
		// SCSI and NVMe report these on the bus device. Virtio
		// reports its serial on the disk itself.
		d.Model = w.diskAttr(dir, "device/model")
		d.Serial = w.diskAttr(dir, "serial", "device/serial")
		if d.Serial == "" {
			d.Serial = w.scsiVPD80Serial(dir)
		}
		// A by-id name follows the disk. Keep these before the name
		// of the port so a manifest can prefer the disk itself.
		for _, id := range w.diskIDNames(dir, d) {
			d.StableNames = append(d.StableNames, DiskByID+id)
		}
		if path := w.diskPathName(dir, name); path != "" {
			d.StableNames = append(d.StableNames, DiskByPath+path)
		}
		measurements.fail(machine.FillRequestLimits(sysBlock, &d))
		disks = append(disks, d)
	}
	return disks, w.err
}

// Init creates these links after it claims storage. The names must be
// available before the links exist, including inside machine-operator.
const (
	DiskByID   = "/dev/disk/by-id/"
	DiskByPath = "/dev/disk/by-path/"
)

func (w *sysfsWalk) physicalDisk(dir string) bool {
	// A virtual device such as loop or zram has no bus device.
	path := filepath.Join(dir, "device")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return false
	} else if err != nil {
		w.fail(err)
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		w.fail(err)
		return false
	}
	if !info.IsDir() {
		w.fail(fmt.Errorf("%s is not a device directory", path))
		return false
	}
	// An eMMC boot, general-purpose or RPMB area points back to
	// the data area's block device. Only the data area itself can
	// hold a role. Its device link points to the card on the mmc bus.
	subsystem, err := filepath.EvalSymlinks(filepath.Join(path, "subsystem"))
	if err != nil && (!os.IsNotExist(err) || strings.HasPrefix(filepath.Base(dir), "mmcblk")) {
		w.fail(err)
		return false
	}
	return filepath.Base(subsystem) != "block"
}

// A missing optional attribute is normal. Other read errors can
// conceal a second disk with the same stable name.
func (w *sysfsWalk) diskAttr(dir string, names ...string) string {
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			return strings.Trim(string(raw), "\x00 \t\n\r\v\f")
		}
		// SCSI returns ENXIO when the drive lacks the VPD page
		// for this attribute. Check that the drive is still there.
		if errors.Is(err, unix.ENXIO) && (name == "device/serial" || name == "device/wwid") {
			bus, probeErr := filepath.EvalSymlinks(filepath.Join(dir, "device/subsystem"))
			if probeErr == nil && filepath.Base(bus) == "scsi" {
				continue
			}
		}
		if !os.IsNotExist(err) {
			w.fail(err)
		}
	}
	return ""
}
