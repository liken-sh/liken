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

type gateLab struct {
	alterLease func(*kubernetes.Lease)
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
	g.reads.gate.approve = true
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
		before := now.Add(-10 * time.Second)
		g.reads.sightings.observe(name, before, before)
		g.reads.sightings.observe(name, now, now)
	}
	return g
}

func (g *gateLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := func(obj any) { _ = json.NewEncoder(w).Encode(obj) }
	if r.URL.Path == g.deniedPath {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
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

func (g *gateLab) expect(reason string) {
	g.t.Helper()
	if c := g.pass(); c == nil || c.Reason != reason || c.ObservedGeneration != g.doc.Metadata.Generation {
		g.t.Fatalf("got %+v, want FluxSyncTransferReady reason %s", c, reason)
	}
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

func TestFluxGateCannotCreateANewApprovalOnThePreparationRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.reads.gate.approve = approveFluxTransfers
		g.expect("FluxTransferBlocked")
		if g.doc.Status.FluxSyncTransfer.ApprovedID != "" || len(g.attempts) != 0 {
			t.Fatal("approval on the preparation release")
		}
		g.doc.Status.FluxSyncTransfer.ApprovedID = handoffID
		g.expect("FluxTransferApproved")
		for i := range g.machines {
			g.machines[i].Status.FluxSyncTransfer.RetiredID = handoffID
		}
		g.expect("FluxTransferActive")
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
