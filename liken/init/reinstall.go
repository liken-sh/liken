package main

// A reinstall writes a new liken install over a disk that already has
// one.
//
// A liken.reinstall boot blanks the disks that the machine's manifest
// declares, and then installs as liken.install does.
//
// A person asks for this by choosing the stick's "wipe and reinstall
// as <name>" menu entry, for a manifest that declares these disks.
// Choosing it is the confirmation, because the console has no other
// way to ask.
//
// A declared disk can be a name under /dev/disk/by-id/ or
// /dev/disk/by-path/. The wipe resolves it as the claim does. When a
// name matches two disks, the wipe blanks neither, because a wrong
// guess would erase a disk that the manifest does not declare.
//
// Blanking the partition table does not erase the file systems.
// Partitions start a megabyte into the disk, so a claim that writes
// the same layout puts the old file systems back at the same offsets.
// Storage formats each partition created on this boot. Data in unused
// sectors can still survive a reinstall.

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/disks"
	"github.com/liken-sh/liken/liken/machine"
)

const (
	// installParam makes a boot install onto a blank disk.
	installParam = "liken.install"
	// reinstallParam makes a boot reclaim its manifest's disks first,
	// then install.
	reinstallParam = "liken.reinstall"
)

// installing reports whether this boot installs liken onto the
// machine's disks, either onto blank disks (liken.install) or after
// blanking them (liken.reinstall).
func installing() bool {
	return bootParam(installParam) || bootParam(reinstallParam)
}

// The first MiB covers the primary GPT. The last covers the backup,
// which would otherwise describe the old partitions after a wipe.
const wipeRegion = 1 << 20

type wipeTarget struct {
	declared  string
	file      *os.File
	sizeBytes int64
}

func reclaimManifestDisks(dir string) error {
	seed, err := loadSeed(dir, bootParamValue("liken.machine"))
	if err != nil {
		return fmt.Errorf("reading the seed manifest for its disks: %w", err)
	}
	if seed.m.Metadata.Name == "" {
		return fmt.Errorf("%w: the seed manifest has no machine name", errIdentity)
	}
	spec := seed.m.Spec.Storage
	if err := spec.Validate(); err != nil {
		return err
	}
	if spec.SystemA == nil || spec.SystemB == nil {
		return fmt.Errorf("the seed manifest must declare both system slots")
	}
	if (spec.BIOSBoot == nil) != (spec.BootHome == nil) {
		return fmt.Errorf("the seed manifest must declare biosBoot and bootHome together")
	}
	if !firmwareIsUEFI() && spec.BIOSBoot == nil {
		return fmt.Errorf("this machine boots by BIOS and its spec declares no biosBoot role")
	}

	// A stable name and a kernel name can refer to the same disk.
	// Plan them together in the same role order as a fresh claim.
	var order []string
	resolved := make(map[string]string)
	groups := make(map[string][]machine.DeclaredRole)
	for _, role := range spec.Roles() {
		node, ok := resolved[role.Device]
		if !ok {
			node, err = awaitDevice(role.Device)
			if err != nil {
				return err
			}
			resolved[role.Device] = node
		}
		if groups[node] == nil {
			order = append(order, node)
		}
		groups[node] = append(groups[node], role)
	}

	files, err := installFileSizes(seed.m.Metadata.Name, spec.BIOSBoot != nil)
	if err != nil {
		return err
	}

	// Keep every device open through the wipe. A missing or read-only
	// device must stop the reinstall while all disks are still intact.
	var targets []wipeTarget
	for _, node := range order {
		roles := groups[node]
		if err := oneSizelessRole(node, roles); err != nil {
			return err
		}
		disk := diskByPath(node)
		if disk == nil || disk.SizeBytes < 2*wipeRegion {
			return fmt.Errorf("cannot reclaim %s: disk missing or too small for both wipe regions", node)
		}
		parts, err := planPartitions(node, roles, disk.SizeBytes/disks.SectorSize)
		if err != nil {
			return err
		}
		if err := checkSlotSizes(parts, files); err != nil {
			return err
		}
		f, err := os.OpenFile(node, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		targets = append(targets, wipeTarget{roles[0].Device, f, int64(disk.SizeBytes)})
	}
	// A second disk can attach with the same serial while another
	// disk is still missing, or the kernel can reuse a device name.
	for declared, node := range resolved {
		disk, err := resolveDeclaredDisk(declared)
		if err != nil {
			return err
		}
		if disk == nil || devicePath(*disk) != node {
			return fmt.Errorf("disk %s no longer resolves to %s", declared, node)
		}
	}
	// Settlement finds partitions by their labels regardless of disk.
	// It reads machineState even when the seed omits it, and the
	// installer writes GRUB whenever it finds a biosBoot partition.
	for _, part := range discoverPartitions() {
		if groups[devRoot+"/"+part.disk] != nil {
			continue
		}
		role, ok := strings.CutPrefix(part.partName, machine.PartitionPrefix)
		if !ok {
			continue
		}
		name := machine.StorageRoleName(role)
		if name == machine.MachineStateRole || name == machine.BIOSBootRole || spec.Role(name) != nil {
			return fmt.Errorf("partition %s on undeclared disk %s has the conflicting label %s", part.name, part.disk, part.partName)
		}
	}
	return wipeDisks(targets, rereadTable)
}

// awaitDevice waits up to declaredDiskDeadline for a declared disk to
// attach, as an install does (resolve.go), and returns the kernel
// device node to open. The manifest declares the disk, so
// a disk that is still missing at the deadline is an error.
func awaitDevice(declared string) (string, error) {
	disk, err := awaitDeclaredDisk(declared,
		fmt.Sprintf("liken: reinstall: waiting for %s to attach", declared))
	switch {
	case err != nil:
		return "", err
	case disk == nil:
		return "", fmt.Errorf("disk %s did not attach within %s", declared, declaredDiskDeadline)
	}
	return devicePath(*disk), nil
}

func wipeDisks(targets []wipeTarget, reread func(*os.File) error) error {
	var changed []string
	for _, target := range targets {
		wrote, err := blankDisk(target, reread)
		if wrote {
			changed = append(changed, target.declared)
		}
		if err != nil {
			if len(changed) == 0 {
				return fmt.Errorf("blanking %s: %w", target.declared, err)
			}
			return fmt.Errorf("changed disks: %s. Error blanking %s: %w", strings.Join(changed, ", "), target.declared, err)
		}
		fmt.Printf("liken: reinstall: reclaimed %s\n", target.declared)
	}
	return nil
}

// A partial first write can destroy the table even when WriteAt
// returns an error. Include that disk in the report.
func blankDisk(target wipeTarget, reread func(*os.File) error) (bool, error) {
	f := target.file
	zeros := make([]byte, wipeRegion)
	if n, err := f.WriteAt(zeros, 0); err != nil {
		return n > 0, fmt.Errorf("zeroing the start of the disk: %w", err)
	}
	if _, err := f.WriteAt(zeros, target.sizeBytes-wipeRegion); err != nil {
		return true, fmt.Errorf("zeroing the end of the disk: %w", err)
	}
	if err := f.Sync(); err != nil {
		return true, fmt.Errorf("flushing the disk: %w", err)
	}
	return true, reread(f)
}

// Without a reread the kernel can still expose the old machineState
// partition. Settlement could then load the manifest we are replacing.
func rereadTable(f *os.File) error {
	if _, err := unix.IoctlRetInt(int(f.Fd()), unix.BLKRRPART); err != nil {
		return fmt.Errorf("re-reading the partition table: %w", err)
	}
	unix.Sync()
	return nil
}
