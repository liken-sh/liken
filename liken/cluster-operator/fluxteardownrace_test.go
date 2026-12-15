package main

import (
	"net/http"
	"testing"

	"github.com/liken-sh/liken/liken/cluster"
)

func TestTeardownRequiresACurrentRetraction(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*cluster.Cluster)
	}{
		{"enabled", func(c *cluster.Cluster) { c.Spec.Features = fluxCluster().Spec.Features }},
		{"replacement", func(c *cluster.Cluster) { c.Metadata.UID = "replacement" }},
		{"generation", func(c *cluster.Cluster) { c.Metadata.Generation++ }},
		{"unfinished transfer", func(c *cluster.Cluster) { c.Status.FluxSyncTransfer.ApprovedID = handoffID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fluxRemovalAPI{live: retractedCluster(), controller: true}
			tc.edit(f.live)
			got := tearDownFlux(testClient(t, f), retractedCluster())
			if got == nil || got.Reason != "FluxTeardownStale" || len(f.writes) > 0 {
				t.Fatalf("stale retraction returned %+v and wrote %v", got, f.writes)
			}
		})
	}
}

func TestTeardownStopsWhenFluxReturnsMidPass(t *testing.T) {
	for _, tc := range []struct{ name, method, path string }{
		{"controller stopped", http.MethodDelete, teardownDeployment},
		{"finalizer removed", http.MethodPatch, teardownSync},
		{"sync removed", http.MethodDelete, teardownSync},
		{"RBAC removed", http.MethodDelete, teardownRole},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fluxRemovalAPI{live: retractedCluster(), controller: tc.path == teardownDeployment, finalizers: []string{"finalizers.fluxcd.io"}}
			edited := false
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if edited && r.Method != http.MethodGet {
					t.Errorf("sent %s %s after re-enablement", r.Method, r.URL.Path)
				}
				f.ServeHTTP(w, r)
				if r.Method == tc.method && r.URL.Path == tc.path {
					edited = true
					f.live.Spec.Features = fluxCluster().Spec.Features
					f.live.Metadata.Generation++
				}
			})
			tearDownFlux(testClient(t, h), retractedCluster())
			if !edited || f.namespaceGone {
				t.Fatalf("edited %t, namespace removed %t", edited, f.namespaceGone)
			}
		})
	}
}

func TestTeardownGuardsTheExactSyncVersion(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		finalizers    []string
	}{
		{"no patch", "9", nil}, {"after patch", "10", []string{"finalizers.fluxcd.io"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fluxRemovalAPI{finalizers: tc.finalizers}
			got := tearDownFlux(testClient(t, f), retractedCluster())
			if got != nil || f.deletedVersion != tc.version || f.deletedUID != "sync-id" || !f.accepted {
				t.Fatalf("got %+v, delete UID %q version %q accepted %t", got, f.deletedUID, f.deletedVersion, f.accepted)
			}
		})
	}
}

func TestTeardownCannotDeleteAfterAControllerRestoresTheFinalizer(t *testing.T) {
	f := &fluxRemovalAPI{finalizers: []string{"finalizers.fluxcd.io"}, restoreFinalizer: true}
	got := tearDownFlux(testClient(t, f), retractedCluster())
	if f.accepted || f.namespaceGone || got == nil || got.Reason != "FluxObjectDeleteFailed" {
		t.Fatalf("accepted %t, got %+v, want a rejected stale delete", f.accepted, got)
	}
}
