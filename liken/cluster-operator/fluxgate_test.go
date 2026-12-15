package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

const (
	gateNodes       = "/api/v1/nodes"
	gateInventories = "/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations"
)

type gateLab struct {
	nodes         []writerObject
	owners        []writerObject
	approvalReads []string
	alterLease    func(*kubernetes.Lease)
	*writerAPI
	reads               *fleetReader
	recorded            *eventstest.Events
	machines            []machine.Machine
	requests            []disruption.Disruption
	changed             map[string]time.Time
	deniedPath          string
	rejectStatus, prune bool
	writes, wakes       int
}

func newGateLab(t *testing.T) *gateLab {
	t.Helper()
	now := time.Now()
	f := writerFixture(t)
	g := &gateLab{writerAPI: f, changed: map[string]time.Time{"node-a": now, "node-b": now}}
	f.doc.Metadata.ResourceVersion = "30"
	f.doc.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{}
	f.doc.Spec.FluxSyncTransfer.Machines["node-b"] = "uid-b"
	f.doc.Spec.Leaders = []string{"node-a"}
	f.doc.Spec.Version = "2026.10.05-001"
	f.doc.Spec.Releases.Catalog = []cluster.ReleaseCatalogEntry{
		{Version: f.doc.Spec.Version, Digest: "sha256:" + strings.Repeat("a", 64)},
		{Version: "2026.10.04-001", Digest: "sha256:" + strings.Repeat("b", 64)},
	}
	g.reads, g.recorded = recordingReader(t, g)
	g.reads.gate.term = f.lease
	g.reads.gate.wake = func() { g.wakes++ }
	for _, suffix := range []string{"a", "b"} {
		name := "node-" + suffix
		m := machine.Machine{Metadata: api.ObjectMeta{Name: name, UID: "uid-" + suffix, Generation: 1}}
		m.Status.ObservedGeneration = 1
		m.Status.Role = f.doc.Role(name)
		m.Status.Phase = api.PhaseUpdatePending
		m.Status.Version.Liken = f.doc.Spec.Version
		m.Status.Boot.Slot = "A"
		m.Status.Boot.Time = &now
		m.Status.FluxSyncTransfer = &machine.FluxSyncTransferStatus{
			Protocol: machine.FluxSyncProtocol, BootID: machine.BootID(m.Status.Boot), CheckedID: handoffID,
			SlotA: f.doc.Spec.Releases.Catalog[0].Digest, SlotB: f.doc.Spec.Releases.Catalog[1].Digest,
		}
		g.machines = append(g.machines, m)
		g.nodes = append(g.nodes, writerObject{"metadata": map[string]any{"name": name}})
		before := now.Add(-10 * time.Second)
		g.reads.sightings.observe(name, before, before)
		g.reads.sightings.observe(name, now, now)
	}
	return g
}

func (g *gateLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(obj any) { _ = json.NewEncoder(w).Encode(obj) }
	if r.URL.Path == gateNodes || r.URL.Path == gateInventories {
		g.approvalReads = append(g.approvalReads, r.URL.Path)
	}
	if r.URL.Path == g.deniedPath {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case gateNodes:
		if r.URL.Query().Get("labelSelector") != "liken.sh/machine=true" {
			g.t.Errorf("unexpected Node selector %s", r.URL.RawQuery)
		}
		write(map[string]any{"items": g.nodes})
	case gateInventories:
		write(map[string]any{"items": append([]writerObject{g.target}, g.owners...)})
	case kubernetes.MachinesPath:
		write(map[string]any{"items": g.machines})
	case kubernetes.DisruptionsPath:
		write(map[string]any{"items": g.requests})
	case leasesPath:
		var leases []kubernetes.Lease
		for _, m := range g.machines {
			var l kubernetes.Lease
			l.Metadata.Name = m.Metadata.Name
			l.Spec.HolderIdentity = "boot-" + machine.BootID(m.Status.Boot)
			l.Metadata.OwnerReferences = []kubernetes.OwnerReference{{Name: m.Metadata.Name, UID: m.Metadata.UID, Kind: "Machine"}}
			l.Spec.RenewTime = g.changed[m.Metadata.Name].UTC().Format("2006-01-02T15:04:05.000000Z07:00")
			if g.alterLease != nil {
				g.alterLease(&l)
			}
			leases = append(leases, l)
		}
		write(map[string]any{"items": leases})
	case clusterPath("lab") + "/status":
		g.writes++
		var sent cluster.Cluster
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			g.t.Error(err)
			http.Error(w, "invalid", 400)
			return
		}
		if g.rejectStatus || sent.Metadata.ResourceVersion == "" || sent.Metadata.ResourceVersion != g.doc.Metadata.ResourceVersion {
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		if g.prune {
			sent.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{}
		}
		sent.Metadata.ResourceVersion = fmt.Sprint(30 + g.writes)
		g.doc = &sent
		write(&sent)
	default:
		g.writerAPI.ServeHTTP(w, r)
	}
}

func (g *gateLab) pass() *api.Condition {
	g.t.Helper()
	now := time.Now()
	doc := g.doc
	s := fleetDecision{phase: api.PhaseReady, condition: api.Condition{Type: "MachinesReady", Status: api.ConditionTrue}}
	rollout := rollout{progressing: api.Condition{Type: "Progressing", Status: api.ConditionFalse}}
	s.flux = g.reads.decideFlux(doc, g.machines, g.changed, rollout.turns, now)
	publishClusterStatus(g.reads, doc, s, rollout, nil, "", "", now)
	return api.FindCondition(g.doc.Status.Conditions, "FluxSyncTransferReady")
}

func (g *gateLab) expect(reason string) *api.Condition {
	g.t.Helper()
	c := g.pass()
	if c == nil || c.Reason != reason || c.ObservedGeneration != g.doc.Metadata.Generation {
		g.t.Fatalf("got %+v, want FluxSyncTransferReady reason %s", c, reason)
	}
	return c
}

func TestFluxGatePersistsEachStepBeforeTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.expect("FluxTransferApproved")
		got := g.doc.Status.FluxSyncTransfer
		if got.ApprovedID != handoffID || got.ActiveID != "" || got.AdoptedID != "" || got.Protocol != machine.FluxSyncProtocol || got.PodUID != g.lease.PodUID {
			t.Fatalf("bad approval %+v", got)
		}
		g.machines[0].Status.FluxSyncTransfer.RetiredID = handoffID
		g.expect("FluxTransferApproved")
		if g.doc.Status.FluxSyncTransfer.ActiveID != "" {
			t.Fatal("activated with a follower still seeding")
		}
		g.machines[1].Status.FluxSyncTransfer.RetiredID = handoffID
		g.expect("FluxTransferActive")
		if s := g.doc.Status.FluxSyncTransfer; s.ActiveID != handoffID || s.AdoptedID != "" || len(g.attempts) != 0 {
			t.Fatalf("wrote before activation %+v %v", s, g.attempts)
		}
		g.expect("FluxTransferActive")
		g.expect("FluxTransferActive")
		if g.doc.Status.FluxSyncTransfer.AdoptedID != "" || len(g.attempts) != 2 {
			t.Fatalf("expected stamps before adoption, got %v", g.attempts)
		}
		g.expect("FluxTransferAdopted")
		writes := g.writes
		g.expect("FluxTransferAdopted")
		if g.doc.Status.FluxSyncTransfer.AdoptedID != handoffID || g.writes != writes || g.wakes == 0 {
			t.Fatalf("unsettled adoption: %+v", g.doc.Status.FluxSyncTransfer)
		}
		g.doc.Spec.Features = nil
		g.expect("FluxTransferAdopted")
		if g.doc.Status.FluxSyncTransfer.AdoptedID != handoffID || len(g.attempts) != 2 {
			t.Fatal("feature removal changed the handoff")
		}
	})
}

func TestFluxGateNeedsAnExplicitRequestAndBothVerifiedSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		request := g.doc.Spec.FluxSyncTransfer
		g.doc.Spec.FluxSyncTransfer = nil
		for i := range g.machines {
			g.machines[i].Status.FluxSyncTransfer.CheckedID = ""
		}
		if c := g.pass(); c != nil || g.doc.Status.FluxSyncTransfer.ApprovedID != "" || len(g.attempts) != 0 {
			t.Fatalf("started a transfer with only Flux enabled: %+v", c)
		}

		g.doc.Spec.FluxSyncTransfer = request
		g.doc.Metadata.Generation++
		g.machines[0].Status.FluxSyncTransfer.CheckedID = request.ID
		follower := g.machines[1].Status.FluxSyncTransfer
		follower.Problem = "Check slot B for a complete release.yaml that supports Flux sync transfer"
		c := g.expect("FluxTransferBlocked")
		if !strings.Contains(c.Message, "node-b") || !strings.Contains(c.Message, "slot B") ||
			g.doc.Status.FluxSyncTransfer.ApprovedID != "" || len(g.attempts) != 0 {
			t.Fatalf("expected the follower's fallback to block approval, got %+v", c)
		}

		follower.Problem = ""
		follower.CheckedID = request.ID
		g.expect("FluxTransferApproved")
		if s := g.doc.Status.FluxSyncTransfer; s.ApprovedID != request.ID || s.ActiveID != "" || len(g.attempts) != 0 {
			t.Fatalf("expected only approval after verification, got %+v", s)
		}
	})
}

func TestFluxGateRechecksTheRequestBeforeApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		cached := *g.doc
		g.doc.Spec.FluxSyncTransfer = nil
		g.doc.Metadata.Generation++
		got := g.reads.decideFlux(&cached, g.machines, g.changed, nil, time.Now())
		if got.transfer == nil || got.transfer.Status != api.ConditionFalse || got.status.ApprovedID != "" || len(g.attempts) != 0 {
			t.Fatalf("approved a withdrawn request: %+v", got)
		}
	})
}

func TestFluxGateRefusesUnstoredApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.rejectStatus = true
		g.pass()
		g.pass()
		if got := postedAbout(g.recorded, clusterKind, "lab"); len(got) > 0 || len(g.attempts) > 0 || g.doc.Status.FluxSyncTransfer.ApprovedID != "" {
			t.Fatalf("acted on a refused write: %v", got)
		}
		g.rejectStatus = false
		g.expect("FluxTransferApproved")
		g.rejectStatus = true
		for i := range g.machines {
			g.machines[i].Status.FluxSyncTransfer.RetiredID = handoffID
		}
		g.pass()
		g.pass()
		if len(g.attempts) != 0 || g.doc.Status.FluxSyncTransfer.ActiveID != "" {
			t.Fatal("a rejected activation started the writer")
		}
	})
}

func TestFluxGateChecksLiveMembershipBeforeBothDecisions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		stale := slices.Clone(g.machines)
		g.machines = g.machines[:1]
		check := func() {
			decision := g.reads.decideFlux(g.doc, stale, g.changed, nil, time.Now())
			if decision.transfer == nil || decision.transfer.Status != api.ConditionFalse || !strings.Contains(decision.transfer.Message, "node-b") {
				t.Fatalf("unexpected gate result: %+v", decision.transfer)
			}
		}
		check()
		g.doc.Status.FluxSyncTransfer.ApprovedID = handoffID
		for i := range stale {
			stale[i].Status.FluxSyncTransfer.RetiredID = handoffID
		}
		check()
	})
}

func TestFluxGateWaitsQuietlyDuringTheApprovedRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.expect("FluxTransferApproved")
		g.machines[1].Status.Phase = api.PhaseUpdating
		turns := []cluster.RebootTurn{{Machine: "node-b"}}
		got := g.reads.decideFlux(g.doc, g.machines, g.changed, turns, time.Now())
		if got.transfer == nil || got.transfer.Reason != "FluxTransferApproved" || got.status.ActiveID != "" {
			t.Fatalf("an approved restart should keep the operator waiting, got %+v", got.transfer)
		}
	})
}

func TestFluxGateRefusesRemovalAfterLosingTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.expect("FluxTransferApproved")
		g.doc.Spec.Features = nil
		g.doc.Spec.FluxSyncTransfer = nil
		g.expect("FluxTransferBlocked")
		if g.doc.Status.FluxSyncTransfer.ApprovedID != handoffID || fluxTeardownAllowed(g.doc) {
			t.Fatal("lost the protection of the prior approval")
		}
	})
}
