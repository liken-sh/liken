package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func fluxRelease(version string) *fakeRelease {
	r := makeRelease(version)
	r.document = bytes.Replace(r.document, []byte("\nartifacts:"), []byte("\n  annotations:\n    liken.sh/flux-sync-protocol: \"1\"\nartifacts:"), 1)
	r.digest = "sha256:" + machine.ManifestHash(r.document)
	return r
}

func installFluxSlots(t *testing.T, a, b *fakeRelease) {
	t.Helper()
	dirs := map[string]string{"A": activeSlot(t), "B": t.TempDir()}
	saved := systemSlotDir
	t.Cleanup(func() { systemSlotDir = saved })
	systemSlotDir = func(s string) string { return dirs[s] }
	for slot, release := range map[string]*fakeRelease{"A": a, "B": b} {
		if err := os.WriteFile(filepath.Join(dirs[slot], "release.yaml"), release.document, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func markFluxRetired(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, machine.FluxSyncRetiredFile), []byte(fluxTransition+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestFluxSyncProtectionPrecedesSlotWrites(t *testing.T) {
	for _, tc := range []struct {
		name    string
		protect func(*testing.T, *cluster.Cluster)
	}{
		{"approval", func(_ *testing.T, c *cluster.Cluster) {
			c.Spec.FluxSyncTransfer = &cluster.FluxSyncTransfer{ID: fluxTransition}
			c.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		}},
		{"lost spec", func(_ *testing.T, c *cluster.Cluster) { c.Status.FluxSyncTransfer.ActiveID = fluxTransition }},
		{"lost Cluster", func(t *testing.T, _ *cluster.Cluster) { markFluxRetired(t, stateDir) }},
		{"lost machineState", func(t *testing.T, _ *cluster.Cluster) { markFluxRetired(t, systemSlotDir("B")) }},
		{"unreadable record", func(t *testing.T, _ *cluster.Cluster) {
			if err := os.Mkdir(filepath.Join(systemSlotDir("A"), machine.FluxSyncRetiredFile), 0700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				isolatePass(t)
				fallback := fluxRelease("0.1.1")
				installFluxSlots(t, fluxRelease("0.1.0"), fallback)
				legacy := makeRelease("0.2.0")
				var hits atomic.Int64
				server := serveRelease(t, &hits, legacy)
				fetcher := fetcherFor(server)
				facts := slotBackedFacts("0.1.0", "A")
				if err := settleSystemReleaseLifecycle(stateDir, facts, nil); err != nil {
					t.Fatal(err)
				}
				live := clusterWithTarget(legacy.version)
				live.Spec.Releases.Source = fetchFor(legacy, "", "").source
				live.Spec.Releases.Catalog[1].Digest = legacy.digest
				tc.protect(t, live)
				decide := func() convergence {
					return convergeSystemRelease(machine.SystemReleases(stateDir), live, autoMachine(), facts, fetcher, turnGranted, nil)
				}
				decide()
				awaitSettled(fetcher)
				c := decide()
				if c.stage || c.requestReboot || c.condition.Reason != "FluxSyncIncompatible" || conditionPhase(c.condition) != api.PhaseBlocked {
					t.Errorf("legacy release after transfer: %+v", c)
				}
				if hits.Load() != 1 {
					t.Errorf("requested %d files, want only release.yaml", hits.Load())
				}
				if _, digest, err := machine.ReadFluxSlot(systemSlotDir("B")); err != nil || digest != fallback.digest {
					t.Fatalf("lost fallback %q: %v", digest, err)
				}
			})
		})
	}
}

func TestFluxSyncProtectionWithdrawsAnIncompatibleStageOffline(t *testing.T) {
	isolatePass(t)
	legacy := makeRelease("0.2.0")
	installFluxSlots(t, fluxRelease("0.1.0"), legacy)
	markFluxRetired(t, systemSlotDir("A"))
	store, _ := stagedStore(t, legacy.version, legacy.digest)
	live := clusterWithTarget(legacy.version)
	live.Spec.Releases.Catalog[1].Digest = legacy.digest
	live.Spec.Releases.Source = ""
	c := convergeSystemRelease(store, live, autoMachine(), slotBackedFacts("0.1.0", "A"), nil, turnGranted, nil)
	if !c.withdraw || len(c.manifest) != 0 || c.requestReboot || c.condition.Reason != "FluxSyncIncompatible" {
		t.Fatalf("an unprotected stage could boot with a separate reboot: %+v", c)
	}
}

func TestFluxSyncProtectionAllowsCompatibleStageAfterRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		installFluxSlots(t, fluxRelease("0.1.0"), fluxRelease("0.1.1"))
		markFluxRetired(t, systemSlotDir("B"))
		target := fluxRelease("0.2.0")
		server := serveRelease(t, new(atomic.Int64), target)
		fetcher := fetcherFor(server)
		facts := slotBackedFacts("0.1.0", "A")
		if err := settleSystemReleaseLifecycle(stateDir, facts, nil); err != nil {
			t.Fatal(err)
		}
		live := clusterWithTarget(target.version)
		live.Spec.Releases.Source = fetchFor(target, "", "").source
		live.Spec.Releases.Catalog[1].Digest = target.digest
		decide := func() convergence {
			return convergeSystemRelease(machine.SystemReleases(stateDir), live, autoMachine(), facts, fetcher, turnGranted, nil)
		}
		decide()
		awaitSettled(fetcher)
		c := decide()
		if !c.stage || !c.requestReboot {
			t.Fatalf("compatible release blocked: %+v", c)
		}
		if id, err := machine.ReadFluxRetirement(systemSlotDir("B")); err != nil || id != fluxTransition {
			t.Fatalf("lost guard %q: %v", id, err)
		}

		store := machine.SystemReleases(stateDir)
		if err := store.WriteStaged(c.manifest); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(systemSlotDir("B"), "release.yaml")); err != nil {
			t.Fatal(err)
		}
		if invalid := decide(); !invalid.withdraw || invalid.requestReboot {
			t.Fatal("the changed slot is still staged")
		}
		if err := store.WithdrawStaged(); err != nil {
			t.Fatal(err)
		}
		if retry := decide(); retry.stage || retry.requestReboot {
			t.Fatal("restaged a missing slot from a cached verification")
		}
		awaitSettled(fetcher)
		if _, digest, err := machine.ReadFluxSlot(systemSlotDir("B")); err != nil || digest != target.digest {
			t.Fatalf("slot not restored: %q, %v", digest, err)
		}

	})
}

func TestPendingFluxSyncTransferAllowsRollbackToPreparation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		preparation := fluxRelease("0.0.9")
		hits := new(atomic.Int64)
		server := serveRelease(t, hits, preparation)
		f := fetcherFor(server)
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		previous, _, err := renderCluster("lab", live.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := machine.ClusterManifests(stateDir).WriteStaged(previous); err != nil {
			t.Fatal(err)
		}
		live.Spec.Version = preparation.version
		live.Spec.Releases.Source = fetchFor(preparation, "", "").source
		live.Spec.Releases.Catalog = append(live.Spec.Releases.Catalog, cluster.ReleaseCatalogEntry{Version: preparation.version, Digest: preparation.digest})
		putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPassWithFetcher(t, p.reader, m, f)
		if c := api.FindCondition(m.Status.Conditions, "ClusterConverged"); c == nil || c.Reason != "FluxSyncTransferPending" {
			t.Errorf("unexpected transfer status: %+v", c)
		}
		awaitSettled(f)
		if hits.Load() != 0 {
			t.Fatal("started replacing the fallback before a pass withdrew the pending transfer")
		}
		if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw != nil {
			t.Fatal("the rollback left a transfer staged")
		}
		m, _ = rebootPassWithFetcher(t, p.reader, m, f)
		if snap := awaitSettled(f); snap.state != fetchVerified {
			t.Fatalf("rollback download: %+v", snap)
		}
		check := observeIntents(t)
		rebootPassWithFetcher(t, p.reader, m, f)
		check("reboot-intent.yaml")
		raw, err := machine.SystemReleases(stateDir).LoadStaged()
		if err != nil {
			t.Fatal(err)
		}
		target, err := machine.ParseSystemRelease(raw)
		if err != nil || target.Version != preparation.version || target.ReleaseDigest != preparation.digest {
			t.Fatalf("staged release: %+v, %v", target, err)
		}
		if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw != nil {
			t.Fatalf("staged transfer during rollback: %s, %v", raw, err)
		}
	})
}

func TestRetiredHostRechecksTheReleaseSlotForRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target *fakeRelease
		allow  bool
	}{
		{"compatible", fluxRelease("0.2.0"), true},
		{"legacy", makeRelease("0.2.0"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatePass(t)
			installFluxSlots(t, fluxRelease("0.1.0"), tc.target)
			markFluxRetired(t, systemSlotDir("B"))
			live := clusterWithTarget(tc.target.version)
			live.Spec.Releases.Catalog[1].Digest = tc.target.digest
			store, _ := stagedStore(t, tc.target.version, tc.target.digest)
			d := readDocument(store, "system release", "VersionConverged", nil)
			err := d.checkRecoveryRelease(live, slotBackedFacts("0.1.0", "A"))
			if (err == nil) != tc.allow {
				t.Errorf("recovery eligibility: %v, want allowed %t", err, tc.allow)
			}
		})
	}
}

func TestRetiredHostWithdrawsAnUnreadableTrialBeforeRecovery(t *testing.T) {
	isolatePass(t)
	markFluxRetired(t, stateDir)
	store := machine.SystemReleases(stateDir)
	if err := store.WriteStaged([]byte("broken")); err != nil {
		t.Fatal(err)
	}
	live := clusterWithTarget("0.2.0")
	c := convergeSystemRelease(store, live, autoMachine(), slotBackedFacts("0.1.0", "A"), nil, turnGranted, nil)
	if !c.withdraw || c.requestReboot || c.condition.Reason != "FluxSyncIncompatible" {
		t.Fatalf("unreadable trial: %+v", c.condition)
	}
}
