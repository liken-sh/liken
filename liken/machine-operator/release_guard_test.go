package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestReleaseDestination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		store := machine.SystemReleases(root)
		settleSystemReleaseLifecycle(root, slotFacts("0.1.5", "A"), nil)
		facts := slotBackedFacts("0.1.0", "B")
		facts.Storage.MachineState.Backing = machine.BackingPartition
		settleSystemReleaseLifecycle(root, facts, nil)
		f, requests := refusingFetcher(t)
		convergeSystemRelease(store, clusterWithTarget("0.2.0"), autoMachine(), facts, f, turnAwaiting, nil)
		snap := awaitSettled(f)
		if requests.Load() != 0 {
			t.Errorf("fetch targets slot %s, request count %d, want zero", snap.fetch.slot, requests.Load())
		}
	})
}

func TestReleasePromotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, store := passOnOtherSlot(t)
		if err := factsTree.WriteVersion(machine.VersionStatus{Liken: "0.2.0"}); err != nil {
			t.Fatal(err)
		}
		staged, _, err := machine.RenderSystemRelease("0.2.0", "B", "sha256:abcd")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.WriteStaged(staged); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(store.Dir(), "proven.yaml")
		if err := os.Rename(path, path+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		_, out := rebootPass(t, p.reader)
		if out.failureCount() == 0 {
			t.Fatal("expected a failed promotion")
		}
		if got, err := store.LoadStaged(); err != nil || string(got) != string(staged) {
			t.Fatalf("lost trial record after failed promotion, err=%v", err)
		}
		// A restart can proceed independently of release proof. Let it finish.
		if err := machine.ClearRestartIntent(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, p.reader)
		if got, err := store.LoadProven(); err != nil || string(got) != string(staged) {
			t.Fatalf("failed to retry promotion: got %s, err=%v", got, err)
		}
	})
}

func TestReleaseRetarget(t *testing.T) {
	store, _ := stagedStore(t, "0.1.5", "sha256:abcd")
	target := clusterWithTarget("0.2.0")
	target.Spec.Releases.Source = ""
	facts := slotBackedFacts("0.1.0", "A")
	c := convergeSystemRelease(store, target, autoMachine(), facts, nil, turnAwaiting, nil)
	carryOutConvergence(c, store, t.TempDir(), "system release", time.Now(), nil)
	if staged, err := store.LoadStaged(); err != nil || staged != nil {
		t.Errorf("%s left the old target staged, err=%v", c.condition.Reason, err)
	}
}

func TestReturnToProvenTakesOneTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		store := machine.SystemReleases(root)
		settleSystemReleaseLifecycle(root, slotFacts("0.1.5", "A"), nil)
		facts := slotBackedFacts("0.1.0", "B")
		boot := time.Now()
		facts.Boot.Time = &boot
		facts.Storage.MachineState.Backing = machine.BackingPartition
		m := autoMachine()
		target := clusterWithTarget("0.2.0")
		f, requests := refusingFetcher(t)
		decide := func(t turn) convergence { return convergeSystemRelease(store, target, m, facts, f, t, nil) }
		m.Spec.RebootPolicy = machine.RebootManual
		if c := decide(turnGranted); c.condition.Reason != "RebootPending" || c.requestReboot || c.stage {
			t.Fatalf("Manual: %+v", c)
		}
		m.Spec.RebootPolicy = machine.RebootAuto
		if c := decide(turnAwaiting); c.condition.Reason != "AwaitingTurn" || c.requestReboot {
			t.Fatalf("without a grant: %+v", c)
		}
		c := decide(turnGranted)
		if !c.requestReboot || c.stage || c.pending == nil {
			t.Fatalf("granted: %+v", c)
		}
		if err := validateReleaseReturn(store, c, clusterWithTarget("0.1.0"), machine.BootID(facts.Boot)); err == nil {
			t.Fatal("accepted a changed target")
		}
		if err := validateReleaseReturn(store, c, target, machine.BootID(facts.Boot)); err != nil {
			t.Fatal(err)
		}
		if !decide(turnGranted).requestReboot {
			t.Fatal("lost retry on the same boot")
		}
		boot = boot.Add(time.Minute)
		if c := decide(turnGranted); c.condition.Reason != "ReturnFailed" || c.requestReboot {
			t.Fatalf("loop on second boot: %+v", c)
		}
		if snap := awaitSettled(f); requests.Load() != 0 || snap.state == fetchRunning {
			t.Fatal("fetched before return")
		}
		facts = slotBackedFacts("0.1.5", "A")
		facts.Storage.MachineState.Backing = machine.BackingPartition
		settleSystemReleaseLifecycle(root, facts, nil)
		if c := decide(turnAwaiting); c.condition.Reason != "Downloading" {
			t.Fatalf("after return: %+v", c)
		}
		if snap := awaitSettled(f); snap.fetch.slot != "B" || requests.Load() == 0 {
			t.Errorf("after return: %+v", snap)
		}
	})
}

func passOnOtherSlot(t *testing.T) (changePass, machine.ManifestStore) {
	t.Helper()
	p := newChangePass(t, expiredDrainNode())
	p.withdrawReboot(t)
	if err := factsTree.WriteBootSlot("B"); err != nil {
		t.Fatal(err)
	}
	if err := factsTree.WriteVersion(machine.VersionStatus{Liken: "0.1.0"}); err != nil {
		t.Fatal(err)
	}
	storage := labFacts().Storage
	storage.SystemA.Backing = machine.BackingPartition
	storage.SystemB.Backing = machine.BackingPartition
	if err := factsTree.WriteStorage(storage); err != nil {
		t.Fatal(err)
	}
	c, err := p.cluster("lab")
	if err != nil {
		t.Fatal(err)
	}
	target := clusterWithTarget("0.2.0")
	c.Spec.Version = target.Spec.Version
	c.Spec.Releases = target.Spec.Releases
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
		t.Fatal(err)
	}
	if err := settleSystemReleaseLifecycle(stateDir, slotFacts("0.1.5", "A"), nil); err != nil {
		t.Fatal(err)
	}
	return p, machine.SystemReleases(stateDir)
}

func TestReturnToProvenCoversRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, store := passOnOtherSlot(t)
		check := observeIntents(t)
		m, _ := rebootPass(t, p.reader)
		check("reboot-intent.yaml")
		if attempted, err := store.LoadAttempted(); err != nil || attempted != "return:"+machine.BootID(m.Status.Boot) {
			t.Errorf("attempted %q, error %v", attempted, err)
		}
		if staged, err := store.LoadStaged(); err != nil || staged != nil {
			t.Errorf("armed a trial: %s, %v", staged, err)
		}
	})
}

func TestAnUnreadableSlotRecordAllowsOnlyARestart(t *testing.T) {
	for _, name := range []string{"proven.yaml", "staged.yaml", "rejection.yaml", "attempted"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, store := passOnOtherSlot(t)
				path := filepath.Join(store.Dir(), name)
				if name == "proven.yaml" {
					if err := os.Rename(path, path+".saved"); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				check := observeIntents(t)
				m, out := rebootPass(t, p.reader)
				check("restart-intent.yaml")
				if out.failureCount() == 0 {
					t.Errorf("no retry for %s, pending %+v", name, m.Status.Pending)
				}
			})
		})
	}
}

func TestReturnRechecksStageAndProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, store := passOnOtherSlot(t)
		target := clusterWithTarget("0.2.0")
		facts := slotBackedFacts("0.1.0", "B")
		facts.Boot.Time = &claimPassBoot
		c := convergeSystemRelease(store, target, autoMachine(), facts, nil, turnGranted, nil)
		if err := store.WriteStaged([]byte("replacement")); err != nil {
			t.Fatal(err)
		}
		if err := validateReleaseReturn(store, c, target, machine.BootID(facts.Boot)); err == nil {
			t.Error("accepted new staged release")
		}
		if err := store.WithdrawStaged(); err != nil {
			t.Fatal(err)
		}
		if err := store.WriteProven([]byte("replacement")); err != nil {
			t.Fatal(err)
		}
		if err := validateReleaseReturn(store, c, target, machine.BootID(facts.Boot)); err == nil {
			t.Error("accepted replacement proof")
		}
		if got, err := store.LoadAttempted(); err != nil || got != "" {
			t.Errorf("attempted %q despite conflict: %v", got, err)
		}
	})
}

func TestManualReturnWaitsForApprovalAndNamesTheProvenSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, store := passOnOtherSlot(t)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check()
		if marker, err := store.LoadAttempted(); marker != "" || err != nil {
			t.Fatalf("attempt before approval: %q %v", marker, err)
		}
		d := p.own(t)
		d.Spec.ApprovedHash = d.Spec.Hash
		if err := writeRequest(p.client, http.MethodPut, requestPath(d.Metadata.Name), &d); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, p.reader)
		check("reboot-intent.yaml")
		intent, err := machine.ReadRebootIntent(operatorRunDir)
		if err != nil || intent == nil || !strings.Contains(intent.Reason, "return to proven slot A") {
			t.Fatalf("intent for an unstaged return: %+v %v", intent, err)
		}
	})
}

func TestNoReturnForAnUpdateWithNoSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, store := passOnOtherSlot(t)
		target := clusterWithTarget("0.2.0")
		target.Spec.Releases.Source = ""
		c := convergeSystemRelease(store, target, autoMachine(), slotBackedFacts("0.1.0", "B"), nil, turnGranted, nil)
		if c.condition.Reason != "NoReleaseSource" || c.pending != nil || c.requestReboot {
			t.Errorf("unexpected reboot for a release we cannot fetch: %+v", c)
		}
	})
}

func TestInterruptedReturnToProven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, store := passOnOtherSlot(t)
		check := observeIntents(t)
		readOnly(t, operatorRunDir)
		m, out := rebootPass(t, p.reader)
		check()
		if out.failureCount() < 1 {
			t.Fatal("expected a failed reboot request")
		}
		marker, err := store.LoadAttempted()
		if err != nil || marker != "return:"+machine.BootID(m.Status.Boot) {
			t.Fatal(err, marker)
		}
		if err = os.Chmod(operatorRunDir, 0700); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, &reader{client: p.client})
		check("reboot-intent.yaml")
		rebootPass(t, &reader{client: p.client})
		check()
		if err = os.Remove(filepath.Join(operatorRunDir, "reboot-intent.yaml")); err != nil {
			t.Fatal(err)
		}
		staged, err := machine.ClusterManifests(stateDir).LoadStaged()
		if err != nil || len(staged) == 0 {
			t.Fatal(err)
		}
		runningClusterPath = seedFile(t, string(staged))
		if err = factsTree.WriteBootClusterManifest(machine.ManifestSourceStaged, machine.ManifestHash(staged)); err != nil {
			t.Fatal(err)
		}
		nextBoot := claimPassBoot.Add(time.Minute)
		if err = factsTree.WriteBootTime(&nextBoot); err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPass(t, &reader{client: p.client})
		check()
		c := api.FindCondition(m.Status.Conditions, "VersionConverged")
		if c == nil || c.Reason != "ReturnFailed" {
			t.Fatal(c)
		}
		rebootPass(t, &reader{client: p.client})
		check()
	})
}
