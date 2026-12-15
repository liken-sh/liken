package main

// spec.storage.<role>.device is a kernel device path (/dev/vda) or a
// stable name under /dev/disk/by-id/ or /dev/disk/by-path/
// (machine/storage.go explains both forms). The claim and the reinstall
// must find the disk that the name refers to.
//
// The lookup does not read /dev/disk, because init creates those links
// (disklinks.go) only after the boot steps finish, so they do not exist
// yet when init claims a disk. resolveDeclaredDisk computes each attached
// disk's names from the same sysfs walk that disklinks.go uses.

import (
	"fmt"
	"strings"
	"time"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

// declaredDiskDeadline is how long awaitDeclaredDisk waits for a disk
// before the boot reports it missing.
const declaredDiskDeadline = 30 * time.Second

// awaitDeclaredDisk resolves a declared device, and while no disk
// matches, resolves it again on each block uevent (blockwait.go) until
// declaredDiskDeadline. A disk can attach after its controller's driver
// has loaded: a SATA link or a USB device takes time to come up, and
// the kernel detects an mmc card from a workqueue that can run up to a
// second later. At the deadline it returns nil with no error, and the
// caller reports the missing disk. It does not retry an error, because
// a name that matches two disks still matches them after a wait. It
// prints notice once before the first wait.
func awaitDeclaredDisk(declared string, notice string) (*machine.BlockDevice, error) {
	var disk *machine.BlockDevice
	var err error
	looks := 0
	awaitBlockDevices(declaredDiskDeadline, func() bool {
		looks++
		disk, err = resolveDeclaredDisk(declared)
		if err != nil || disk != nil {
			return true
		}
		if looks == 1 {
			fmt.Println(notice)
		}
		return false
	})
	return disk, err
}

// resolveDeclaredDisk returns the attached disk that a declared device
// refers to, or nil with no error when no disk matches. It returns an
// error when a name matches more than one disk, because a guess could
// partition the wrong disk and destroy its data.
func resolveDeclaredDisk(declared string) (*machine.BlockDevice, error) {
	suffix, ok := strings.CutPrefix(declared, "/dev/disk/")
	if !ok {
		return diskByPath(declared), nil
	}
	tree, _, _ := strings.Cut(suffix, "/")
	if tree != "by-id" && tree != "by-path" {
		return nil, fmt.Errorf("declared device %s is in the /dev/disk/%s tree, and only by-id and by-path names resolve to a disk", declared, tree)
	}
	discovered, err := hardware.IdentifyBlockDevices(sysBlock)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", declared, err)
	}
	matches := machine.DisksNamed(declared, discovered)
	switch len(matches) {
	case 0:
		return nil, nil
	case 1:
		return &matches[0], nil
	}
	var disks []string
	for _, d := range matches {
		disks = append(disks, d.Name)
	}
	return nil, fmt.Errorf("declared device %s matches %d disks (%s), refusing to guess",
		declared, len(matches), strings.Join(disks, ", "))
}
