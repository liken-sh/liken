package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/liken-sh/liken/liken/disks"
	"github.com/liken-sh/liken/liken/machine"
)

type slotFile struct {
	name string
	size uint64
}

// installFileSizes verifies the image and counts each file separately
// because FAT32 rounds each allocation up to a whole cluster.
func installFileSizes(machineName string, bios bool) ([]slotFile, error) {
	release, err := installRelease()
	if err != nil {
		return nil, err
	}
	var files []slotFile
	var menuBytes uint64
	var hasBoot, hasCore bool
	for _, artifact := range release.Artifacts {
		if err := verifyFile(artifact, filepath.Join(releasePayloadDir, artifact.Name)); err != nil {
			return nil, fmt.Errorf("verifying %s against the release document: %w", artifact.Name, err)
		}
		files = append(files, slotFile{artifact.Name, uint64(artifact.Size)})
		switch artifact.Name {
		case "grub-boot.img":
			hasBoot = true
		case "grub-core.img":
			hasCore = true
		case bootMenuName:
			menuBytes = uint64(artifact.Size)
		}
	}
	if bios && (!hasBoot || !hasCore) {
		return nil, fmt.Errorf("the BIOS installer needs both grub-boot.img and grub-core.img in the release document")
	}
	if _, err := verifiedLayerDigest(); err != nil {
		return nil, err
	}
	for _, name := range []string{"release.yaml", machine.LayerName, machine.LayerSidecarName} {
		info, err := os.Stat(filepath.Join(releasePayloadDir, name))
		if err != nil {
			return nil, err
		}
		files = append(files, slotFile{name, uint64(info.Size())})
	}
	if firmwareIsUEFI() {
		if menuBytes == 0 {
			return nil, fmt.Errorf("the release has no %s for the UEFI fallback loader", bootMenuName)
		}
		// writeSlotLoader copies the menu again and creates EFI,
		// EFI/BOOT, loader and loader/entries, each with a cluster.
		files = append(files,
			slotFile{defaultLoaderPath(""), menuBytes},
			slotFile{"loader/loader.conf", uint64(len(slotLoaderConfText()))},
			slotFile{"loader/entries/liken-A.conf", uint64(len(slotLoaderEntryText(releasePayloadDir, installSlot, machineName)))},
			slotFile{"EFI", 1}, slotFile{"EFI/BOOT", 1}, slotFile{"loader", 1}, slotFile{"loader/entries", 1})
	}
	return files, nil
}

func slotBytes(files []slotFile, unit uint64) (uint64, error) {
	roundUp := func(n uint64) uint64 { return (n + unit - 1) / unit * unit }
	// Budget a short entry plus long entries even for names that fit
	// 8.3. Each long entry carries 13 UTF-16 units, including room
	// for a terminator in the last entry.
	entryBytes := func(name string) uint64 {
		return 32 * (2 + uint64(len(utf16.Encode([]rune(name))))/13)
	}
	var data, partial uint64
	root := uint64(32) // volume label
	for _, file := range files {
		if file.size > math.MaxUint32 {
			return 0, fmt.Errorf("%s is %d bytes, and FAT32 permits at most %d bytes per file", file.name, file.size, uint64(math.MaxUint32))
		}
		data += roundUp(file.size)
		if filepath.Dir(file.name) == "." {
			root += entryBytes(file.name)
			// A rename can need both names until the new entry exists.
			partial = max(partial, entryBytes(file.name+".partial"))
		}
	}
	// FAT32Capacity already excludes the root's first cluster.
	return data + roundUp(root+partial) - unit, nil
}

func checkSlotSizes(parts []disks.Partition, files []slotFile, bothSlots bool) error {
	for _, part := range parts {
		role := machine.StorageRoleName(strings.TrimPrefix(part.Name, machine.PartitionPrefix))
		if role == machine.BIOSBootRole {
			_, err := planGRUBFrom(releasePayloadDir, &slotPartition{firstLBA: part.FirstLBA, lastLBA: part.LastLBA})
			if err != nil {
				return err
			}
		}
		if roleMounts[role].fstype != "vfat" {
			continue
		}
		free, unit, err := disks.FAT32Capacity((part.LastLBA - part.FirstLBA + 1) * disks.SectorSize)
		if err != nil {
			return fmt.Errorf("formatting %s: %w", role, err)
		}
		if role != machine.SystemARole && !(bothSlots && role == machine.SystemBRole) {
			continue
		}
		need, err := slotBytes(files, unit)
		if err != nil {
			return err
		}
		if need > free {
			slot := strings.TrimPrefix(string(role), "system")
			return fmt.Errorf("the install image needs %d bytes on slot %s, which has %d bytes free after formatting", need, slot, free)
		}
	}
	return nil
}
