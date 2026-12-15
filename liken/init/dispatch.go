package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

type bootPath string

const (
	reportBoot        bootPath = "report"
	installBoot       bootPath = "install"
	legacyInstallBoot bootPath = "legacy install"
	ordinaryBoot      bootPath = "ordinary"
)

func chooseBootPath() bootPath {
	switch {
	case reporting():
		return reportBoot
	case bootParam(reinstallParam):
		return installBoot
	case bootParam(installParam):
		return legacyInstallBoot
	default:
		return ordinaryBoot
	}
}

var errLegacyInstall = errors.New("liken.install alone cannot authorize a wipe. No disks changed. To erase every declared disk, rebuild the stick and choose wipe and install, or add liken.reinstall to the boot command")

func prepareBoot(path bootPath, clusterPath, machineDir string) (settledBoot, error) {
	switch path {
	case reportBoot:
		// A report may write the stick. Even a conflicting install flag
		// must never take it through storage settlement.
		return settledBoot{}, nil
	case legacyInstallBoot:
		// A plain install entry on an older stick never authorized a wipe.
		return settledBoot{}, errLegacyInstall
	case installBoot:
		// A malformed Cluster would prevent every boot from disk.
		transfer, err := checkSeedCluster(clusterPath)
		if err != nil {
			return settledBoot{}, err
		}
		seed, err := reclaimManifestDisks(machineDir, transfer)
		if err != nil {
			return settledBoot{}, fmt.Errorf("install: %w", err)
		}
		boot, err := settleInstall(seed)
		boot.installTransfer = transfer
		return boot, err
	}
	return settleBoot(machineDir)
}

// A staged manifest can become proven during settlement. Keep the
// original choice alongside the boot record that reports the result.
type settledBoot struct {
	choice          *manifestChoice
	storage         machine.StorageStatus
	boot            machine.BootStatus
	installTransfer *cluster.FluxSyncTransfer
}

func settleBoot(machineDir string) (settledBoot, error) {
	choice, storage, boot, err := settleStorage(machineDir)
	if err != nil {
		return settledBoot{}, err
	}

	// The installer writes liken.slot= into the command line of each
	// boot entry from disk. The operator reads it from the boot record
	// and downloads the next release into the other system slot.
	if slot := bootParamValue("liken.slot"); slot != "" {
		boot.Slot = slot
		fmt.Printf("liken: running from system slot %s\n", slot)
	}

	return settledBoot{choice: choice, storage: storage, boot: boot}, nil
}

// A reboot could start the installer again while the stick is still
// first in the boot order. Power off on both success and failure.
func runInstaller(boot settledBoot) {
	showInstallResult(installToDisk(boot.choice.m.Metadata.Name, boot.storage, boot.installTransfer))
	powerOff()
	for {
		time.Sleep(time.Hour) // PID 1 must not exit, even here
	}
}

func showInstallResult(slot string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: %v\n", err)
		fmt.Fprintln(os.Stderr, "liken: the install did not finish, so the machine is powering off. Check the disks before trying again.")
		holdInstallerConsole("liken: press Enter to power off", true)
	} else {
		holdInstallerConsole(fmt.Sprintf("liken: installed to slot %s. Remove the stick, then press Enter to power off. The next power-on boots from the disk.", slot), false)
	}
}
