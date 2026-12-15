package main

import (
	"bytes"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func interruptedFluxTransfer(t *testing.T, edit func(*cluster.Cluster), reason string) (changePass, []byte) {
	t.Helper()
	p, live := fluxTransferPass(t)
	live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
	edit(live)
	putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
	store := machine.ClusterManifests(stateDir)
	if err := store.WriteProven(clusterDocument(t)); err != nil {
		t.Fatal(err)
	}
	raw, hash, err := renderCluster("lab", live.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteStaged(raw); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAttempted(hash); err != nil {
		t.Fatal(err)
	}
	if err := store.Reject(machine.NewRejection(raw, reason, testNow)); err != nil {
		t.Fatal(err)
	}
	return p, raw
}

const interruptedTrial = "the last boot ran this staged cluster document and never joined the cluster under it"

func TestInterruptedFluxSyncTransferRetriesTheSameRequestOnTheProvenBoot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		retire func(*testing.T)
	}{
		{"before recording retirement", func(*testing.T) {}},
		{"after recording retirement", func(t *testing.T) {
			for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
				markFluxRetired(t, dir)
			}
			if err := factsTree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: fluxTransition, BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot})}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, want := interruptedFluxTransfer(t, func(*cluster.Cluster) {}, interruptedTrial)
				tc.retire(t)
				// A crash can leave the attempt after the rejection
				// moved the trial out of the staged path.
				if err := machine.ClusterManifests(stateDir).WriteAttempted(machine.ManifestHash(want)); err != nil {
					t.Fatal(err)
				}
				check := observeIntents(t)
				m, _ := verifiedFluxPass(t, p.reader)
				check("restart-intent.yaml")
				store := machine.ClusterManifests(stateDir)
				if raw, err := store.LoadStaged(); err != nil || !bytes.Equal(raw, want) {
					t.Fatalf("did not restage the approved transfer: %+v, %v", api.FindCondition(m.Status.Conditions, "ClusterConverged"), err)
				}
				if marker, err := store.LoadAttempted(); err != nil || marker != "" {
					t.Fatalf("init would skip the retry: %q, %v", marker, err)
				}
				if rejected, err := store.LoadRejection(); err != nil || rejected != nil {
					t.Fatalf("old rejection survives: %+v, %v", rejected, err)
				}
			})
		})
	}
}

func TestInterruptedFluxSyncTransferKeepsOtherRejections(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(*cluster.Cluster)
	}{
		{"unrelated edit", interruptedTrial, func(c *cluster.Cluster) { c.Spec.Endpoint = "https://10.10.0.2:6443" }},
		{"render failure", "the staged cluster document does not render a k3s configuration", func(*cluster.Cluster) {}},
		{"different approval", interruptedTrial, func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.ApprovedID = "other" }},
		{"contradictory activation", interruptedTrial, func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.ActiveID = "other" }},
		{"no activation", interruptedTrial, func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.AdoptedID = fluxTransition }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _ := interruptedFluxTransfer(t, tc.edit, tc.reason)
				check := observeIntents(t)
				verifiedFluxPass(t, p.reader)
				check()
				store := machine.ClusterManifests(stateDir)
				if raw, err := store.LoadStaged(); err != nil || raw != nil {
					t.Fatalf("staged rejected change, error %v", err)
				}
				if marker, err := store.LoadAttempted(); err != nil || marker != "" {
					t.Fatalf("init would skip the retry: %q, %v", marker, err)
				}
				if rejected, err := store.LoadRejection(); err != nil || rejected == nil {
					t.Fatalf("lost rejection: %v", err)
				}
			})
		})
	}
}

func TestFluxSyncRecoveryRequiresConsistentDecisionsAndTheSameParticipant(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*cluster.Cluster)
	}{
		{"different activation", func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.ActiveID = "other" }},
		{"missing activation", func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.AdoptedID = fluxTransition }},
		{"previous machine", func(c *cluster.Cluster) { c.Spec.FluxSyncTransfer.Machines["node-1"] = "old-uid" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, live := fluxTransferPass(t)
				live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
				tc.change(live)
				putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
				raw, _, err := renderCluster("lab", live.Spec)
				if err != nil {
					t.Fatal(err)
				}
				if err := machine.ClusterManifests(stateDir).WriteStaged(raw); err != nil {
					t.Fatal(err)
				}
				m, err := p.machine("node-1")
				if err != nil {
					t.Fatal(err)
				}
				facts, err := factsTree.ReadHost()
				if err != nil {
					t.Fatal(err)
				}
				proposal := &proposals{}
				proposal.recoveryInputs(p.reader, "lab", m, facts, nil)
				if err := (action{convergence: &convergence{requestReboot: true}}).ready(proposal.docs); err == nil {
					t.Fatal("unapproved transfer can be applied by recovery")
				}
			})
		})
	}
}

func TestFluxSyncTransferRejectsAnotherRequestsVerification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		proof := &machine.FluxSyncTransferStatus{CheckedID: "another"}
		if wait := fluxTransferWait(live, decisionCluster(), m, proof); wait == "" {
			t.Fatal("the transfer used another request's proof")
		}
	})
}

func TestInterruptedTransferCannotReplaceAnotherProvenCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := interruptedFluxTransfer(t, func(*cluster.Cluster) {}, interruptedTrial)
		live, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		facts, err := factsTree.ReadHost()
		if err != nil {
			t.Fatal(err)
		}
		running := readRunningCluster(runningClusterPath)
		store := machine.ClusterManifests(stateDir)
		d := readDocument(store, "cluster document", "ClusterConverged", nil)
		if err := store.WriteProven(clusterDocument(t, "metrics-server")); err != nil {
			t.Fatal(err)
		}
		if retryInterruptedTransfer(&d, live, facts, running) {
			t.Fatal("the previous proven document changed while checking the rejection")
		}
	})
}
