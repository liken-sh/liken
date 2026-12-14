package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

// Keep only paths and the original documents for comparison. Each boot
// reads its choice from the firmware files and opens the store again.
type releaseDisk struct {
	root, efiDir, grubDir string
	a, b                  []byte
}

func stageB(t *testing.T, firmware string) releaseDisk {
	t.Helper()
	d := releaseDisk{root: t.TempDir()}
	slotHoldingRelease(t, "A", "0.1.0")
	provenRelease(t, d.root, "0.1.0", "A")
	var err error
	d.a, err = machine.SystemReleases(d.root).LoadProven()
	if err != nil {
		t.Fatal(err)
	}
	d.b, _ = stagedRelease(t, d.root, "0.2.0", "B")
	switch firmware {
	case "UEFI":
		d.efiDir = slotFirmware(t, 2, 3)
	case "BIOS":
		d.grubDir = installedGRUBHome(t, map[string]string{"default_slot": "A", "try_slot": ""}).grubDir
	default:
		t.Fatalf("unknown firmware %q", firmware)
	}
	// The proving watch publishes firmware facts from the boot's efivarfs.
	old := efiVarsDir
	efiVarsDir = d.efiDir
	t.Cleanup(func() { efiVarsDir = old })
	return d
}

func (d releaseDisk) actuator() bootActuator {
	if d.efiDir != "" {
		return efiActuator{dir: d.efiDir}
	}
	return grubActuator{grubDir: d.grubDir, machineName: "node-1"}
}

func (d releaseDisk) checkBoot(t *testing.T, next, fallback string) {
	t.Helper()
	if d.efiDir != "" {
		entries := map[string]uint16{"A": 2, "B": 3}
		order := readBootOrder(d.efiDir)
		if len(order) == 0 || order[0] != entries[fallback] {
			t.Fatalf("BootOrder is %v, want slot %s first", order, fallback)
		}
		// UEFI may pin BootNext to the proven slot. After consumption
		// a reset follows BootOrder alone.
		raw, err := readEFIVar(d.efiDir, "BootNext")
		if os.IsNotExist(err) && next == fallback {
			return
		}
		if err != nil || !bytes.Equal(raw, u16le(entries[next])) {
			t.Fatalf("BootNext is % x with error %v, want slot %s", raw, err, next)
		}
		return
	}
	env, err := readGRUBEnv(filepath.Join(d.grubDir, "grubenv"))
	if err != nil {
		t.Fatal(err)
	}
	trial := ""
	if next != fallback {
		trial = next
	}
	if env["default_slot"] != fallback || env["try_slot"] != trial {
		t.Fatalf("grubenv is %v, want default_slot=%s and try_slot=%q", env, fallback, trial)
	}
}

// The firmware or GRUB consumes the one-shot before the kernel starts.
func (d releaseDisk) boot(t *testing.T, next, fallback string) (*machine.SystemRelease, *machine.Rejection) {
	t.Helper()
	d.checkBoot(t, next, fallback)
	if d.efiDir != "" {
		if err := removeEFIVar(d.efiDir, "BootNext"); err != nil {
			t.Fatal(err)
		}
	} else if next != fallback {
		if err := updateGRUBEnv(filepath.Join(d.grubDir, "grubenv"), map[string]string{"try_slot": ""}); err != nil {
			t.Fatal(err)
		}
	}
	boot := machine.BootStatus{}
	trial := settleSystemRelease(d.actuator(), d.root, next, true, &boot)
	return trial, boot.SystemRejection
}

func (d releaseDisk) checkStore(t *testing.T, proven, staged []byte, attempted string) {
	t.Helper()
	store := machine.SystemReleases(d.root)
	if got, err := store.LoadProven(); err != nil || !bytes.Equal(got, proven) {
		t.Fatalf("proven release is %q with error %v, want %q", got, err, proven)
	}
	if got, err := store.LoadStaged(); err != nil || !bytes.Equal(got, staged) || (got == nil) != (staged == nil) {
		t.Fatalf("staged release is %q with error %v, want %q", got, err, staged)
	}
	if got, err := store.LoadAttempted(); err != nil || got != attempted {
		t.Fatalf("attempted hash is %q with error %v, want %q", got, err, attempted)
	}
}

func (d releaseDisk) ordinaryBoot(t *testing.T, slot, preferredAfter string) {
	t.Helper()
	trial, rejection := d.boot(t, slot, slot)
	if trial != nil || rejection != nil {
		t.Fatalf("boot of %s reported trial %+v and rejection %+v, want neither", slot, trial, rejection)
	}
	d.checkBoot(t, preferredAfter, preferredAfter)
}

func (d releaseDisk) tryB(t *testing.T) machine.SystemRelease {
	t.Helper()
	assertAndArmForReboot(d.actuator(), d.root, "A", "")
	d.checkStore(t, d.a, d.b, machine.ManifestHash(d.b))
	trial, rejection := d.boot(t, "B", "A")
	if trial == nil || trial.Slot != "B" || trial.Version != "0.2.0" || rejection != nil {
		t.Fatalf("boot reported trial %+v and rejection %+v, want a trial of 0.2.0 on B", trial, rejection)
	}
	d.checkStore(t, d.a, d.b, machine.ManifestHash(d.b))
	d.checkBoot(t, "A", "A")
	return *trial
}

// Refuse only the last write so the real reboot path leaves the files
// as they stood between the attempted marker and the one-shot.
type interruptedArm struct{ bootActuator }

func (interruptedArm) armTrial(string) (string, error) {
	return "", errors.New("interrupted before the one-shot write")
}

func (d releaseDisk) checkFallback(t *testing.T) {
	t.Helper()
	trial, rejection := d.boot(t, "A", "A")
	if trial != nil || rejection == nil || rejection.Hash != machine.ManifestHash(d.b) ||
		rejection.Reason == "" || rejection.RejectedAt.IsZero() {
		t.Fatalf("fallback reported trial %+v and rejection %+v, want a rejection of %s", trial, rejection, machine.ManifestHash(d.b))
	}
	d.checkStore(t, d.a, nil, "")
	rejected, err := os.ReadFile(filepath.Join(machine.SystemReleases(d.root).Dir(), "rejected.yaml"))
	if err != nil || !bytes.Equal(rejected, d.b) {
		t.Fatalf("rejected release is %q with error %v, want %q", rejected, err, d.b)
	}
	d.checkBoot(t, "A", "A")
	assertAndArmForReboot(d.actuator(), d.root, "A", "")
	trial, again := d.boot(t, "A", "A")
	if trial != nil || again == nil || *again != *rejection {
		t.Fatalf("second boot reported trial %+v and rejection %+v, want the original rejection %+v", trial, again, rejection)
	}
	d.checkStore(t, d.a, nil, "")
	d.checkBoot(t, "A", "A")
}

func TestRecoveryAfterAnInterruptedTrial(t *testing.T) {
	for _, firmware := range []string{"UEFI", "BIOS"} {
		t.Run(firmware+"/before the attempted marker", func(t *testing.T) {
			d := stageB(t, firmware)
			assertProvenSlot(d.actuator(), d.root)
			d.ordinaryBoot(t, "A", "A")
			d.checkStore(t, d.a, d.b, "")
			d.tryB(t)
		})
		t.Run(firmware+"/after the marker but B never ran", func(t *testing.T) {
			d := stageB(t, firmware)
			assertAndArmForReboot(interruptedArm{d.actuator()}, d.root, "A", "")
			d.checkStore(t, d.a, d.b, machine.ManifestHash(d.b))
			d.checkFallback(t)
		})
		t.Run(firmware+"/reset during the trial of B", func(t *testing.T) {
			d := stageB(t, firmware)
			d.tryB(t)
			d.checkFallback(t)
		})
	}
}

func (d releaseDisk) promoteB(t *testing.T) {
	t.Helper()
	if err := machine.SystemReleases(d.root).Promote(); err != nil {
		t.Fatal(err)
	}
	d.checkStore(t, d.b, nil, "")
}

func TestRecoveryAfterPromotion(t *testing.T) {
	for _, firmware := range []string{"UEFI", "BIOS"} {
		t.Run(firmware+"/before the preference write", func(t *testing.T) {
			d := stageB(t, firmware)
			d.tryB(t)
			d.promoteB(t)
			d.ordinaryBoot(t, "A", "B")
			d.checkStore(t, d.b, nil, "")
			d.ordinaryBoot(t, "B", "B")
			d.checkStore(t, d.b, nil, "")
		})
		t.Run(firmware+"/after the preference write", func(t *testing.T) {
			d := stageB(t, firmware)
			trial := d.tryB(t)
			d.promoteB(t)
			settleProvingWatch(d.actuator(), trial, d.root, machine.FactsTree{Dir: t.TempDir()})
			d.ordinaryBoot(t, "B", "B")
			d.checkStore(t, d.b, nil, "")
			d.ordinaryBoot(t, "B", "B")
			d.checkStore(t, d.b, nil, "")
		})
	}
}
