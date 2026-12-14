package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

const (
	previousNetwork = stagedWithMachineState + "  network: {interfaces: [{name: eth0}]}\n"
	editedNetwork   = stagedWithMachineState + "  network: {interfaces: [{name: eth1}]}\n"
)

func networkEditDisk(t *testing.T) (machine.ManifestStore, string) {
	t.Helper()
	store, dir := bootStateDisk(t)
	if err := store.WriteProven([]byte(previousNetwork)); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteStaged([]byte(editedNetwork)); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestNetworkEditWaitsForRejoin(t *testing.T) {
	store, dir := networkEditDisk(t)
	_, _, boot, err := settleStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.LoadProven()
	if err != nil || string(old) != previousNetwork || boot.ManifestSource != machine.ManifestSourceStaged {
		t.Fatalf("proven=%q source=%s err=%v", old, boot.ManifestSource, err)
	}
}

func TestSeedNeedsMoreThanStorage(t *testing.T) {
	store, dir := bootStateDisk(t)
	if _, _, _, err := settleStorage(dir); err != nil {
		t.Fatal(err)
	}
	if raw, err := store.LoadProven(); err != nil || raw != nil {
		t.Fatalf("seed became proven before network setup: %q %v", raw, err)
	}
}

func TestInterruptedNetworkTrialFallsBack(t *testing.T) {
	store, dir := networkEditDisk(t)
	if err := store.BeginNetworkTrial([]byte(editedNetwork)); err != nil {
		t.Fatal(err)
	}
	choice, _, boot, err := settleStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if choice.hash != machine.ManifestHash([]byte(previousNetwork)) || boot.Rejection == nil || boot.Rejection.Hash != machine.ManifestHash([]byte(editedNetwork)) {
		t.Fatalf("boot picked %s with rejection %+v", choice.hash, boot.Rejection)
	}
}

func TestNetworkDeadlineRejectsOnlyAnUnprovenEdit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		joined bool
		resets int
		proven string
	}{
		{"no proof", false, 1, previousNetwork},
		{"joined", true, 0, editedNetwork},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store, dir := networkEditDisk(t)
				choice, _, _, err := settleStorage(dir)
				if err != nil {
					t.Fatal(err)
				}
				requests := make(chan machine.RebootIntent, 1)
				recovery := &trialRecovery{reboots: requests}
				wait := networkDeadline(store, choice.hash, recovery)
				go func() {
					if err := wait(t.Context()); err != nil {
						t.Error(err)
					}
				}()
				time.Sleep(10*time.Minute - time.Second)
				synctest.Wait()
				if len(requests) != 0 {
					t.Fatal("early reset")
				}
				if tc.joined {
					if ok, err := store.ResolveNetworkTrial(choice.hash, ""); err != nil || !ok {
						t.Fatalf("promotion=%v %v", ok, err)
					}
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if len(requests) != tc.resets {
					t.Fatalf("requests=%d", len(requests))
				}
				raw, err := store.LoadProven()
				if err != nil || string(raw) != tc.proven {
					t.Fatalf("wrong proven %q %v", raw, err)
				}
			})
		})
	}
}

func TestNetworkDeadlineBeforeSupervisionResetsOnlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, dir := networkEditDisk(t)
		choice, _, _, err := settleStorage(dir)
		if err != nil {
			t.Fatal(err)
		}
		resets := 0
		recovery := &trialRecovery{root: filepath.Dir(store.Dir()), reset: func(string) { resets++ }}
		recovery.networkTrial(choice.hash)
		wait := networkDeadline(store, choice.hash, recovery)
		if err := wait(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !recovery.recoverFailure(os.ErrInvalid) || resets != 1 {
			t.Fatalf("setup requested power-off or reset %d times, want one reset", resets)
		}
		next, _, _, err := settleStorage(dir)
		if err != nil || next.hash != machine.ManifestHash([]byte(previousNetwork)) {
			t.Fatalf("fallback chose %+v with error %v, want the previous manifest", next, err)
		}
	})
}

func TestNetworkTrialLeavesAnOlderSlotOnlyTheFallback(t *testing.T) {
	store, dir := networkEditDisk(t)
	if _, _, _, err := settleStorage(dir); err != nil {
		t.Fatal(err)
	}
	if raw, err := store.LoadStaged(); err != nil || raw != nil {
		t.Fatalf("old slot would boot %q %v", raw, err)
	}
	if raw, err := store.LoadProven(); err != nil || string(raw) != previousNetwork {
		t.Fatalf("fallback=%q %v", raw, err)
	}
}

func TestNetworkTrialCannotOverwriteUnreadableFallback(t *testing.T) {
	store, dir := bootStateDisk(t)
	if err := store.WriteProven([]byte("kind: [")); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteStaged([]byte(stagedWithMachineState)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := settleStorage(dir); err == nil {
		t.Fatal("started trial despite corrupt fallback")
	}
	if raw, err := store.LoadProven(); err != nil || string(raw) != "kind: [" {
		t.Fatalf("overwrote damaged fallback %q %v", raw, err)
	}
}
