package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestFluxGateRejectsIncompleteEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(g *gateLab)
	}{
		{"missing leader", func(g *gateLab) { g.doc.Spec.Leaders = append(g.doc.Spec.Leaders, "node-c") }},
		{"unlisted machine", func(g *gateLab) { delete(g.doc.Spec.FluxSyncTransfer.Machines, "node-b") }},
		{"replacement", func(g *gateLab) { g.machines[1].Metadata.UID = "replacement" }},
		{"no heartbeat", func(g *gateLab) { delete(g.changed, "node-b") }},
		{"only first heartbeat", func(g *gateLab) { g.reads.sightings.forget("node-b") }},
		{"old heartbeat", func(g *gateLab) { g.changed["node-b"] = time.Now().Add(-time.Minute) }},
		{"heartbeat on another boot", func(g *gateLab) { g.alterLease = func(l *kubernetes.Lease) { l.Spec.HolderIdentity = "boot-new" } }},
		{"old heartbeat sender", func(g *gateLab) { g.alterLease = func(l *kubernetes.Lease) { l.Spec.HolderIdentity = l.Metadata.Name } }},
		{"missing owner", func(g *gateLab) { g.alterLease = func(l *kubernetes.Lease) { l.Metadata.OwnerReferences = nil } }},
		{"replacement owner", func(g *gateLab) {
			g.alterLease = func(l *kubernetes.Lease) { l.Metadata.OwnerReferences[0].UID = "replacement" }
		}},
		{"wrong owner name", func(g *gateLab) {
			g.alterLease = func(l *kubernetes.Lease) { l.Metadata.OwnerReferences[0].Name = "another" }
		}},
		{"wrong owner kind", func(g *gateLab) {
			g.alterLease = func(l *kubernetes.Lease) { l.Metadata.OwnerReferences[0].Kind = "Node" }
		}},
		{"unreadable lease", func(g *gateLab) { g.alterLease = func(l *kubernetes.Lease) { l.Spec.RenewTime = "" } }},
		{"unchecked slots", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.CheckedID = "" }},
		{"another transfer checked", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.CheckedID = "another" }},
		{"missing proof", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer = nil }},
		{"old boot", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.BootID = "previous" }},
		{"old protocol", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.Protocol = "" }},
		{"old slot", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.SlotA = "unknown" }},
		{"missing fallback", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.SlotB = "" }},
		{"unlisted fallback", func(g *gateLab) { g.doc.Spec.Releases.Catalog = g.doc.Spec.Releases.Catalog[:1] }},
		{"wrong running slot", func(g *gateLab) { g.machines[1].Status.Boot.Slot = "B" }},
		{"staged release", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.Problem = "Finish the trial" }},
		{"unproven boot", func(g *gateLab) { g.machines[1].Status.Boot.ManifestSource = machine.ManifestSourceStaged }},
		{"not healthy", func(g *gateLab) { g.machines[1].Status.Phase = api.PhaseLost }},
		{"earlier status", func(g *gateLab) { g.machines[1].Metadata.Generation++ }},
		{"different transfer", func(g *gateLab) { g.machines[1].Status.FluxSyncTransfer.RetiredID = "earlier" }},
		{"open request", func(g *gateLab) { g.requests = []disruption.Disruption{{Spec: disruption.Spec{Machine: "node-a"}}} }},
		{"request denied", func(g *gateLab) { g.deniedPath = kubernetes.DisruptionsPath }},
		{"machine denied", func(g *gateLab) { g.deniedPath = kubernetes.MachinesPath }},
		{"heartbeat denied", func(g *gateLab) { g.deniedPath = leasesPath }},
		{"object replacement", func(g *gateLab) { g.source.metadata()["uid"] = "someone" }},
		{"self-managed sync", func(g *gateLab) {
			g.target["status"] = map[string]any{"inventory": map[string]any{"entries": []map[string]any{{"id": "flux-system_flux-system_kustomize.toolkit.fluxcd.io_Kustomization"}}}}
		}},
		{"target change", func(g *gateLab) { g.doc.Spec.Version = g.doc.Spec.Releases.Catalog[1].Version }},
		{"unmarked", func(g *gateLab) { g.mark = "" }},
		{"older Lease", func(g *gateLab) { g.lease.Transitions++ }},
		{"no version", func(g *gateLab) { g.doc.Metadata.ResourceVersion = "" }},
	} {
		for _, step := range []string{"approve", "activate"} {
			t.Run(step+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					g := newGateLab(t)
					if step == "activate" {
						g.doc.Status.FluxSyncTransfer.ApprovedID = handoffID
						for i := range g.machines {
							g.machines[i].Status.FluxSyncTransfer.RetiredID = handoffID
						}
					}
					tc.change(g)
					got := g.reads.decideFlux(g.doc, g.machines, g.changed, nil, time.Now())
					if got.transfer == nil || got.transfer.Status != api.ConditionFalse || got.status.ApprovedID != g.doc.Status.FluxSyncTransfer.ApprovedID || got.status.ActiveID != "" || len(g.attempts) > 0 {
						t.Fatalf("accepted %s: %+v, %+v", tc.name, got.transfer, got.status)
					}
				})
			})
		}
	}
}

func TestFluxGateWaitsForTurnsAlreadyStoredOrAboutToBeGranted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		turns := []cluster.RebootTurn{{Machine: "node-a"}}
		got := g.reads.decideFlux(g.doc, g.machines, g.changed, turns, time.Now())
		if got.status.ApprovedID != "" {
			t.Fatal("approved alongside a new turn")
		}
		g.doc.Status.RebootTurns = turns
		got = g.reads.decideFlux(g.doc, g.machines, g.changed, nil, time.Now())
		if got.status.ApprovedID != "" {
			t.Fatal("approved while clearing a stored turn")
		}
	})
}

func TestFluxGateNeverRepeatsPrunedCapabilities(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.prune = true
		g.doc.Spec.FluxSyncTransfer = nil
		g.pass()
		g.pass()
		g.pass()
		if g.writes != 1 {
			t.Errorf("attempted %d status writes under an older schema", g.writes)
		}
	})
}

func TestFluxGateNeverActsOnPrunedApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.prune = true
		g.pass()
		g.expect("FluxTransferBlocked")
		writes := g.writes
		g.expect("FluxTransferBlocked")
		events := postedAbout(g.recorded, clusterKind, "lab")
		if g.writes != writes || len(g.attempts) > 0 || slices.ContainsFunc(events, func(s string) bool { return strings.Contains(s, "FluxTransferApproved") }) {
			t.Fatalf("relied on a pruned approval: %v %v", events, g.attempts)
		}
	})
}

func TestFluxGateReportsTheCurrentBinaryAndClearsAnOldPodUID(t *testing.T) {
	t.Setenv("LIKEN_POD_UID", "pod-a")
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		g.doc.Spec.FluxSyncTransfer = nil
		g.reads.gate.term = fluxTerm{}
		g.reads.gate.holder = g.lease.Holder
		g.pass()
		if s := g.doc.Status.FluxSyncTransfer; s.PodUID != "pod-a" || s.Protocol != machine.FluxSyncProtocol {
			t.Fatalf("missing operator identity: %+v", s)
		}
		g.reads.gate.term = fluxTerm{}
		g.reads.gate.holder = ""
		g.pass()
		g.pass()
		if s := g.doc.Status.FluxSyncTransfer; s.PodUID != "" || s.Protocol != "" || g.writes != 2 {
			t.Fatalf("stale capability: %+v, writes %d", s, g.writes)
		}
	})
}

func inventoryOwner(id string) writerObject {
	return writerObject{
		"metadata": map[string]any{"name": "fleet", "namespace": "ops"},
		"status":   map[string]any{"inventory": map[string]any{"entries": []map[string]string{{"id": id}}}},
	}
}

func TestFluxApprovalNeedsAllOperatorHostsAndInventories(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*gateLab)
	}{
		{"missing Node", "node-b", func(g *gateLab) { g.nodes = g.nodes[:1] }},
		{"missing Machine", "node-b", func(g *gateLab) {
			g.machines = g.machines[:1]
			delete(g.doc.Spec.FluxSyncTransfer.Machines, "node-b")
		}},
		{"departing Node", "node-b", func(g *gateLab) { g.nodes[1].metadata()["deletionTimestamp"] = "2026-01-01T00:00:00Z" }},
		{"Nodes denied", "Node", func(g *gateLab) { g.deniedPath = gateNodes }},
		{"inventories denied", "Kustomization", func(g *gateLab) { g.deniedPath = gateInventories }},
		{"another owner of source", "ops/fleet", func(g *gateLab) {
			g.owners = []writerObject{inventoryOwner("flux-system_flux-system_source.toolkit.fluxcd.io_GitRepository")}
		}},
		{"another owner of sync", "ops/fleet", func(g *gateLab) {
			g.owners = []writerObject{inventoryOwner("flux-system_flux-system_kustomize.toolkit.fluxcd.io_Kustomization")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := newGateLab(t)
				tc.change(g)
				c := g.expect("FluxTransferBlocked")
				if !strings.Contains(c.Message, tc.want) || g.doc.Status.FluxSyncTransfer.ApprovedID != "" || len(g.attempts) > 0 {
					t.Fatalf("expected %q to block approval, got %+v", tc.want, c)
				}
			})
		})
	}
}

func TestFluxListsOperatorHostsAndInventoriesOnlyForApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGateLab(t)
		request := g.doc.Spec.FluxSyncTransfer
		g.doc.Spec.FluxSyncTransfer = nil
		g.pass()
		if len(g.approvalReads) != 0 {
			t.Fatalf("read %v without a transfer", g.approvalReads)
		}
		g.doc.Spec.FluxSyncTransfer = request
		g.owners = []writerObject{inventoryOwner("default_hello_apps_Deployment")}
		g.expect("FluxTransferApproved")
		slices.Sort(g.approvalReads)
		if !slices.Equal(g.approvalReads, []string{gateNodes, gateInventories}) {
			t.Fatalf("approval read %v", g.approvalReads)
		}
		g.approvalReads = nil
		for i := range g.machines {
			g.machines[i].Status.FluxSyncTransfer.RetiredID = handoffID
		}
		g.expect("FluxTransferActive")
		if len(g.approvalReads) != 0 {
			t.Fatalf("needed additional permissions to activate: %v", g.approvalReads)
		}
	})
}
