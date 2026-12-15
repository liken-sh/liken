package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

const fluxTransition = "00112233-4455-6677-8899-aabbccddeeff"

func TestFluxSyncApprovalWakesTheMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newPassAPI()
		client, watcher := passClients(t, server)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var wakes atomic.Int32
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() { wakes.Add(1) }, func(string) {})
		awaitCopies(t, r)
		lab, err := kubernetes.GetCluster(client, "lab")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, approved, active string
			count                  int32
		}{
			{"turn only", "", "", 0},
			{"approved", fluxTransition, "", 1},
			{"active", fluxTransition, fluxTransition, 1},
			{"lost status", "", "", 1},
		} {
			wakes.Store(0)
			lab.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-1", Since: testNow}}
			lab.Status.FluxSyncTransfer.ApprovedID = tc.approved
			lab.Status.FluxSyncTransfer.ActiveID = tc.active
			lab, err = kubernetes.PublishClusterStatus(client, lab)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if got := wakes.Load(); got != tc.count {
				t.Errorf("%s woke machine %d times, want %d", tc.name, got, tc.count)
			}
		}
	})
}

func fluxTransferPass(t *testing.T) (changePass, *cluster.Cluster) {
	t.Helper()
	p := newChangePass(t, expiredDrainNode())
	p.withdrawReboot(t)
	m, err := p.machine("node-1")
	if err != nil {
		t.Fatal(err)
	}
	m.Metadata.UID = "uid-node-1"
	m.Spec.Storage = withSystemSlots(m.Spec.Storage)
	if err := factsTree.WriteBootStorage(m.Spec.Storage); err != nil {
		t.Fatal(err)
	}
	putFluxObject(t, p, kubernetes.MachinesPath+"/node-1", m)
	live, err := p.cluster("lab")
	if err != nil {
		t.Fatal(err)
	}
	live.Spec = decisionCluster().Spec
	live.Spec.FluxSyncTransfer = &cluster.FluxSyncTransfer{ID: fluxTransition, Machines: map[string]string{"node-1": m.Metadata.UID}, SourceUID: "source", SyncUID: "sync"}
	a, b := bootableFluxRelease("0.1.0"), bootableFluxRelease("0.2.0")
	installFluxSlots(t, a, b)
	populateFluxPayload(t, systemSlotDir("A"), a)
	populateFluxPayload(t, systemSlotDir("B"), b)
	live.Spec.Releases.Catalog = []cluster.ReleaseCatalogEntry{{Version: a.version, Digest: a.digest}, {Version: b.version, Digest: b.digest}}
	facts := slotBackedFacts(a.version, "A")
	storage := labFacts().Storage
	storage.SystemA, storage.SystemB = facts.Storage.SystemA, facts.Storage.SystemB
	if err := factsTree.WriteStorage(storage); err != nil {
		t.Fatal(err)
	}
	if err := factsTree.WriteVersion(facts.Version); err != nil {
		t.Fatal(err)
	}
	if err := factsTree.WriteBootSlot("A"); err != nil {
		t.Fatal(err)
	}
	return p, live
}

func putFluxObject(t *testing.T, p changePass, path string, obj any) {
	t.Helper()
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.client.RequestJSON(http.MethodPut, path, body, nil); err != nil {
		t.Fatal(err)
	}
}

// Complete the background read before exercising the pass that can
// stage a transfer. Each instance uses a fresh operator process.
func verifiedFluxPass(t *testing.T, r *reader) (*machine.Machine, *passOutcome) {
	t.Helper()
	live, err := r.cluster("lab")
	if err != nil {
		t.Fatal(err)
	}
	facts, err := factsTree.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	if err := settleSystemReleaseLifecycle(stateDir, facts, nil); err != nil {
		t.Fatal(err)
	}
	f := &fetcher{}
	fluxSyncProof(live, facts, f)
	synctest.Wait()
	m, err := r.machine("node-1")
	if err != nil {
		t.Fatal(err)
	}
	return rebootPassWithFetcher(t, r, m, f)
}

func TestFluxSyncTransferWaitsForApprovalThenUsesARestartTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
		m, _ := verifiedFluxPass(t, p.reader)
		s := m.Status.FluxSyncTransfer
		if s == nil || s.Protocol != "1" || s.CheckedID != fluxTransition || s.BootID != machine.BootID(m.Status.Boot) || s.Problem != "" || s.SlotA != live.Spec.Releases.Catalog[0].Digest || s.SlotB != live.Spec.Releases.Catalog[1].Digest || s.RetiredID != "" {
			t.Fatalf("missing release proof before approval: %+v", s)
		}
		if c := api.FindCondition(m.Status.Conditions, "ClusterConverged"); c == nil || c.Reason != "FluxSyncTransferPending" {
			t.Fatalf("waiting for approval: %+v", c)
		}
		store := machine.ClusterManifests(stateDir)
		if raw, err := store.LoadStaged(); err != nil || raw != nil {
			t.Fatalf("staged before approval: %s, %v", raw, err)
		}
		live, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		if _, err := kubernetes.PublishClusterStatus(p.client, live); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)
		verifiedFluxPass(t, p.reader)
		check("restart-intent.yaml")
		raw, err := store.LoadStaged()
		if err != nil {
			t.Fatal(err)
		}
		staged, err := cluster.ParseCluster(raw)
		if err != nil || staged.Spec.FluxSyncTransfer == nil || staged.Spec.FluxSyncTransfer.ID != fluxTransition {
			t.Fatalf("did not stage approved transfer: %s, %v", raw, err)
		}
	})
}

func TestFluxSyncTransferRechecksAfterApproval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *cluster.Cluster)
	}{
		{"wrong approval", func(_ *testing.T, c *cluster.Cluster) { c.Status.FluxSyncTransfer.ApprovedID = "other" }},
		{"replacement", func(_ *testing.T, c *cluster.Cluster) { c.Spec.FluxSyncTransfer.Machines["node-1"] = "old-uid" }},
		{"missing fallback", func(t *testing.T, _ *cluster.Cluster) {
			if err := os.Remove(systemSlotDir("B") + "/release.yaml"); err != nil {
				t.Fatal(err)
			}
		}},
		{"different catalog digest", func(_ *testing.T, c *cluster.Cluster) {
			c.Spec.Releases.Catalog[1].Digest = c.Spec.Releases.Catalog[0].Digest
		}},
		{"return pending", func(t *testing.T, _ *cluster.Cluster) {
			s := machine.SystemReleases(stateDir)
			if err := s.WriteAttempted("pending"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, live := fluxTransferPass(t)
				live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
				tc.change(t, live)
				putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
				m, _ := verifiedFluxPass(t, p.reader)
				c := api.FindCondition(m.Status.Conditions, "ClusterConverged")
				if c == nil || c.Reason != "FluxSyncTransferPending" {
					t.Errorf("gate: %+v", c)
				}
				if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw != nil {
					t.Fatalf("staged unsafe transfer: %s, %v", raw, err)
				}
			})
		})
	}
}

func TestFluxSyncTransferPublishesOnlyThisBootAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
		for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
			markFluxRetired(t, dir)
		}
		boot := machine.BootID(machine.BootStatus{Time: &claimPassBoot})
		for _, tc := range []struct{ id, bootID, want string }{
			{fluxTransition, "old-boot", ""},
			{"11112233-4455-6677-8899-aabbccddeeff", boot, ""},
			{fluxTransition, boot, fluxTransition},
		} {
			if err := factsTree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: tc.id, BootID: tc.bootID}); err != nil {
				t.Fatal(err)
			}
			m, _ := verifiedFluxPass(t, p.reader)
			s := m.Status.FluxSyncTransfer
			if s == nil || s.RetiredID != tc.want {
				t.Fatalf("ack for %s/%s: %+v, want retiredID %q", tc.id, tc.bootID, s, tc.want)
			}
		}
	})
}

func TestFluxSyncTransferRechecksApprovalAfterDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
		changed := false
		client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !changed && r.Method == http.MethodPut && r.URL.Path == kubernetes.MachinesPath+"/node-1/status" {
				changed = true
				doc, err := p.cluster("lab")
				if err != nil {
					t.Error(err)
					return
				}
				doc.Status.FluxSyncTransfer.ApprovedID = ""
				if _, err := kubernetes.PublishClusterStatus(p.client, doc); err != nil {
					t.Error(err)
				}
			}
			p.server.ServeHTTP(w, r)
		}))
		check := observeIntents(t)
		m, _ := verifiedFluxPass(t, &reader{client: client})
		check()
		if c := api.FindCondition(m.Status.Conditions, "ClusterConverged"); c == nil || c.Reason != "InputsChanged" {
			t.Fatalf("late approval loss: %+v", c)
		}
		verifiedFluxPass(t, p.reader)
		if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw != nil {
			t.Fatalf("the unapproved transfer is still staged: %s, %v", raw, err)
		}
	})
}

func TestFluxSyncTransferRecoveryCannotUseAnUnapprovedStage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartWaiting)
		p.requestRecovery(t)
		live, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		live.Spec.FluxSyncTransfer = &cluster.FluxSyncTransfer{ID: fluxTransition, Machines: map[string]string{"node-1": "uid-node-1"}, SourceUID: "source", SyncUID: "sync"}
		raw, _, err := renderCluster("lab", live.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := machine.ClusterManifests(stateDir).WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		p.rememberStage(t, "ClusterConverged", raw)
		check := observeIntents(t)
		verifiedFluxPass(t, p.reader)
		check()
	})
}
