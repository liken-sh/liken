package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

func startSetupTrial(t *testing.T, reset func(string)) (releaseDisk, *trialRecovery) {
	t.Helper()
	d := stageB(t, "UEFI")
	trial := d.tryB(t)
	fakeReleaseStoreWatch(t)
	p := newMachinePlane()
	t.Cleanup(func() { p.shutdown(time.Second) })
	return d, startTrialRecovery(p, d.actuator(), &trial, d.root, machine.FactsTree{Dir: t.TempDir()}, reset)
}

func TestTrialRadio(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		heldConsole(t)
		resets := 0
		d, _ := startSetupTrial(t, func(string) { resets++ })
		r := refusedRadio("wlan0", "lab")
		r.radio.control = stubControl()
		s := scripted(map[string]*connection{"wlan0": r})
		done := make(chan struct{})
		go func() {
			s.passes(routesNowhere()).run([]machine.InterfaceSpec{declaredRadio("wlan0", "lab")}, labCluster())
			close(done)
		}()
		time.Sleep(provingTimeout)
		synctest.Wait()
		if resets != 1 {
			t.Errorf("reset %d times during the radio wait, want once", resets)
		}
		close(r.radio.control.out)
		<-done
		d.checkFallback(t)
	})
}

func TestTrialHandsItsRemainingTimeToSupervision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, recovery := startSetupTrial(t, func(string) { t.Error("reset without stopping k3s") })
		time.Sleep(provingTimeout / 2)
		requests := make(chan machine.RebootIntent, 1)
		recovery.supervise(requests)
		time.Sleep(provingTimeout / 2)
		synctest.Wait()
		if len(requests) != 1 {
			t.Errorf("received %d requests at the original deadline, want one", len(requests))
		}
	})
}

func TestTrialCannotRebootOnUnreadableEvidence(t *testing.T) {
	for _, file := range []string{"proven.yaml", "staged.yaml"} {
		t.Run(file, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
				w.beforeDeadline(t)
				if err := os.WriteFile(filepath.Join(machine.SystemReleases(w.root).Dir(), file), []byte("broken"), 0o600); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if len(w.reboots) != 0 {
					t.Errorf("received %d reboot requests with %s unreadable, want none", len(w.reboots), file)
				}
				w.checkBoot(t, "A", "A")
			})
		})
	}
}

func TestEarlyTrialRequiresTheAttemptedSlot(t *testing.T) {
	_, mounts := machineStateDisk(t)
	provenRelease(t, manifestPeekPoint, "0.1.0", "A")
	_, hash := stagedRelease(t, manifestPeekPoint, "0.2.0", "B")
	if ok, err := earlyTrial("B"); ok || err != nil {
		t.Fatalf("unattempted trial returned %t, %v, want false, nil", ok, err)
	}
	if err := machine.SystemReleases(manifestPeekPoint).WriteAttempted(hash); err != nil {
		t.Fatal(err)
	}
	if ok, err := earlyTrial("A"); ok || err != nil {
		t.Fatalf("proven boot returned %t, %v, want false, nil", ok, err)
	}
	if ok, err := earlyTrial("B"); !ok || err != nil {
		t.Fatalf("attempted trial returned %t, %v, want true, nil", ok, err)
	}
	if mounts.mounted != 0 || len(mounts.flags) != 3 || mounts.flags[2]&unix.MS_RDONLY == 0 {
		t.Fatalf("mounts %+v, want a read-only peek followed by unmount", mounts)
	}
}

func TestTrialTimeoutsRequestOnlyOneReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resets := 0
		_, recovery := startSetupTrial(t, func(string) { resets++ })
		recovery.timeout(t.Context(), "network trial")
		time.Sleep(provingTimeout)
		synctest.Wait()
		if resets != 1 {
			t.Errorf("reset %d times, want once", resets)
		}
	})
}

func TestTrialMissingK3sResetsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var resets []string
		d, recovery := startSetupTrial(t, func(reason string) { resets = append(resets, reason) })
		_, err := os.Stat(filepath.Join(t.TempDir(), "k3s"))
		recovery.recoverFailure(err)
		time.Sleep(provingTimeout)
		synctest.Wait()
		if len(resets) != 1 || resets[0] != err.Error() {
			t.Errorf("resets %q, want one describing the missing k3s binary", resets)
		}
		d.checkFallback(t)
	})
}

func TestTrialTimeoutLeavesAnUnattemptedSlotRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
		w.beforeDeadline(t)
		if err := machine.SystemReleases(w.root).WriteAttempted("an earlier release"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(w.reboots) != 0 {
			t.Errorf("received %d requests for a different attempt, want none", len(w.reboots))
		}
		w.checkBoot(t, "A", "A")
	})
}

func TestTrialNetworkSetupFailureResets(t *testing.T) {
	root := t.TempDir()
	store := machine.MachineManifests(root)
	original := []byte(stagedWithMachineState + "  network: {interfaces: [{name: eth0}]}\n")
	edit := []byte(stagedWithMachineState + "  network: {interfaces: [{name: eth1}]}\n")
	if err := store.WriteProven(original); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteStaged(edit); err != nil {
		t.Fatal(err)
	}
	hash := machine.ManifestHash(edit)
	if err := store.BeginNetworkTrial(edit); err != nil {
		t.Fatal(err)
	}
	var reason string
	recovery := startTrialRecovery(newMachinePlane(), nil, nil, root, machine.FactsTree{}, func(s string) { reason = s })
	recovery.networkTrial(hash)
	recovery.recoverFailure(os.ErrInvalid)
	if reason != os.ErrInvalid.Error() {
		t.Errorf("reset reason %q, want %q", reason, os.ErrInvalid)
	}
	rejection, err := store.LoadRejection()
	if err != nil || rejection == nil || rejection.Hash != hash {
		t.Fatalf("rejection %+v, error %v, want a rejection of the network edit", rejection, err)
	}
}
