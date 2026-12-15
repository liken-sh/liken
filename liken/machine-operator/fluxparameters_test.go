package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func adoptedFluxEdit(t *testing.T) (changePass, *cluster.Cluster, []byte) {
	t.Helper()
	p, live := fluxTransferPass(t)
	live.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{
		ApprovedID: fluxTransition, ActiveID: fluxTransition, AdoptedID: fluxTransition,
	}
	live.Spec.Features = map[string]*cluster.FeatureConfig{
		"flux": {"repository": "ssh://git@forge.example/fleet.git", "branch": "main", "path": "old"},
	}
	boot, hash, err := renderCluster("lab", live.Spec)
	if err != nil {
		t.Fatal(err)
	}
	runningClusterPath = seedFile(t, string(boot))
	if err := factsTree.WriteBootClusterManifest(machine.ManifestSourceProven, hash); err != nil {
		t.Fatal(err)
	}
	if err := machine.ClusterManifests(stateDir).WriteProven(boot); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
		markFluxRetired(t, dir)
	}
	if err := factsTree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: fluxTransition, BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot})}); err != nil {
		t.Fatal(err)
	}
	live.Spec.Features["flux"] = &cluster.FeatureConfig{"repository": "ssh://git@forge.example/fleet.git", "branch": "new", "path": "new"}
	return p, live, boot
}

func TestAdoptedFluxEditDoesNotStageOrAskForATurn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, *cluster.Cluster)
	}{
		{"branch and path", func(*testing.T, *cluster.Cluster) {}},
		{"withdraw an unused stage", func(t *testing.T, c *cluster.Cluster) {
			raw, _, err := renderCluster("lab", c.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := machine.ClusterManifests(stateDir).WriteStaged(raw); err != nil {
				t.Fatal(err)
			}
		}},
		{"release rollback", func(_ *testing.T, c *cluster.Cluster) { c.Spec.Version = "0.0.9" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, live, boot := adoptedFluxEdit(t)
				tc.prepare(t, live)
				putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
				check := observeIntents(t)
				m, _ := verifiedFluxPass(t, p.reader)
				check()
				if c := api.FindCondition(m.Status.Conditions, "ClusterConverged"); c == nil || c.Status != api.ConditionTrue || c.Reason != "HostSettingsMatch" {
					t.Fatalf("host still waits for Flux settings, %+v", c)
				}
				if c := api.FindCondition(m.Status.Conditions, "ClusterProven"); c == nil || c.Status != api.ConditionTrue {
					t.Fatalf("next boot still has a staged change, %+v", c)
				}
				if m.Status.Phase == api.PhaseUpdatePending || len(m.Status.Pending) != 0 {
					t.Fatalf("unexpected phase %s, pending %v", m.Status.Phase, m.Status.Pending)
				}
				store := machine.ClusterManifests(stateDir)
				if raw, err := store.LoadStaged(); err != nil || raw != nil {
					t.Fatalf("unexpected stage %q, %v", raw, err)
				}
				if raw, err := store.LoadProven(); err != nil || !bytes.Equal(raw, boot) {
					t.Fatalf("changed the proven boot, %q, %v", raw, err)
				}
			})
		})
	}
}

func TestOnlyAdoptedFluxParametersCanSkipHostConvergence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*testing.T, *cluster.Cluster)
	}{
		{"no adoption", func(_ *testing.T, c *cluster.Cluster) { c.Status.FluxSyncTransfer.AdoptedID = "" }},
		{"missing guard", func(t *testing.T, c *cluster.Cluster) {
			if err := os.Remove(filepath.Join(systemSlotDir("B"), machine.FluxSyncRetiredFile)); err != nil {
				t.Fatal(err)
			}
		}},
		{"prior boot", func(t *testing.T, c *cluster.Cluster) {
			if err := factsTree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: fluxTransition, BootID: "old"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"feature disabled", func(_ *testing.T, c *cluster.Cluster) { delete(c.Spec.Features, "flux") }},
		{"host endpoint change", func(_ *testing.T, c *cluster.Cluster) { c.Spec.Endpoint = "https://10.10.0.8:6443" }},
		{"k3s setting change", func(_ *testing.T, c *cluster.Cluster) { c.Spec.Runtime.K3s.GoMemoryLimit = "off" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, live, _ := adoptedFluxEdit(t)
				tc.edit(t, live)
				putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
				m, _ := verifiedFluxPass(t, p.reader)
				if c := api.FindCondition(m.Status.Conditions, "ClusterConverged"); c == nil || c.Status == api.ConditionTrue {
					t.Fatalf("host change was ignored, %+v", c)
				}
				if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw == nil {
					t.Fatalf("missing stage, %v", err)
				}
			})
		})
	}
}
