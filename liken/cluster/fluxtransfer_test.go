package cluster

import "testing"

func TestFluxSyncTransferNeedsARestartEvenWhenFluxIsDisabled(t *testing.T) {
	before := ClusterSpec{}
	after := ClusterSpec{FluxSyncTransfer: &FluxSyncTransfer{
		ID:        "00112233-4455-6677-8899-aabbccddeeff",
		Machines:  map[string]string{"node-1": "uid-1"},
		SourceUID: "source", SyncUID: "sync",
	}}
	if !RestartApplies(before, after) || NextBootApplies(before, after) {
		t.Fatal("a transfer alone must restart k3s")
	}
	if RestartApplies(after, before) {
		t.Fatal("a restart would undo the transfer")
	}
	after.Leaders = []string{"node-2"}
	if RestartApplies(before, after) {
		t.Fatal("a transfer hid a change of leaders")
	}
}

func TestFluxSyncTransferRequiresCompleteSeed(t *testing.T) {
	if _, err := ParseCluster([]byte("kind: Cluster\nspec:\n  fluxSyncTransfer:\n    id: 00112233-4455-6677-8899-aabbccddeeff\n")); err == nil {
		t.Fatal("accepted a seed missing the participants and Flux object UIDs")
	}
}

func TestTransferRejectsAnUnidentifiedParticipant(t *testing.T) {
	for _, tc := range []struct {
		name     string
		machines map[string]string
	}{
		{"empty roster", map[string]string{}},
		{"missing name", map[string]string{" ": "uid"}},
		{"missing UID", map[string]string{"node-1": " "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := FluxSyncTransfer{ID: "00112233-4455-6677-8899-aabbccddeeff",
				SourceUID: "source", SyncUID: "sync", Machines: tc.machines}
			if err := request.Validate(); err == nil {
				t.Fatal("accepted a roster that cannot identify every machine")
			}
		})
	}
}

func TestFluxParameterChangesAfterTransfer(t *testing.T) {
	spec := func(branch string) ClusterSpec {
		return ClusterSpec{
			Features: map[string]*FeatureConfig{
				"flux": {"repository": "ssh://git@forge.example/fleet.git", "branch": branch},
			},
			FluxSyncTransfer: &FluxSyncTransfer{
				ID:        "00112233-4455-6677-8899-aabbccddeeff",
				Machines:  map[string]string{"node-1": "uid-1"},
				SourceUID: "source", SyncUID: "sync",
			},
		}
	}
	for _, tc := range []struct {
		name          string
		change        func(a, b *ClusterSpec)
		next, restart bool
	}{
		{"branch only", func(a, b *ClusterSpec) {}, true, false},
		{"plus origin", func(a, b *ClusterSpec) { b.Origin = OriginAdopted }, true, true},
		{"plus restart", func(a, b *ClusterSpec) { b.Runtime.K3s.GoMemoryLimit = "off" }, false, true},
		{"plus reboot", func(a, b *ClusterSpec) { b.Leaders = []string{"node-2"} }, false, false},
		{"disable", func(a, b *ClusterSpec) { delete(b.Features, "flux") }, false, true},
		{"enable", func(a, b *ClusterSpec) { delete(a.Features, "flux") }, false, true},
		{"untransferred", func(a, b *ClusterSpec) { a.FluxSyncTransfer = nil; b.FluxSyncTransfer = nil }, false, true},
		{"first transfer", func(a, b *ClusterSpec) { a.FluxSyncTransfer = nil }, false, true},
		{"invalid", func(a, b *ClusterSpec) { a.FluxSyncTransfer.ID = ""; b.FluxSyncTransfer.ID = "" }, false, true},
		{"different participants", func(a, b *ClusterSpec) { b.FluxSyncTransfer.Machines["node-1"] = "other" }, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := spec("old"), spec("new")
			tc.change(&a, &b)
			originalA, originalB := a.Features["flux"], b.Features["flux"]
			if got := NextBootApplies(a, b); got != tc.next {
				t.Errorf("next boot = %v", got)
			}
			if got := RestartApplies(a, b); got != tc.restart {
				t.Errorf("restart = %v", got)
			}
			if a.Features["flux"] != originalA || b.Features["flux"] != originalB {
				t.Fatal("classifying a transfer changed a caller's feature map")
			}
		})
	}
}

func TestTransferredFluxOnlyKeepsOtherHostChanges(t *testing.T) {
	newSpec := func(branch string) ClusterSpec {
		return ClusterSpec{
			Features:         map[string]*FeatureConfig{FeatureFlux: {"repository": "ssh://git@forge.example/fleet.git", "branch": branch}},
			FluxSyncTransfer: &FluxSyncTransfer{ID: "00112233-4455-6677-8899-aabbccddeeff", Machines: map[string]string{"node-1": "uid-1"}, SourceUID: "source", SyncUID: "sync"},
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*ClusterSpec)
		only   bool
	}{
		{"parameters", func(*ClusterSpec) {}, true},
		{"release", func(s *ClusterSpec) { s.Version = "0.0.9" }, true},
		{"unchanged", func(s *ClusterSpec) { (*s.Features[FeatureFlux])["branch"] = "old" }, false},
		{"endpoint", func(s *ClusterSpec) { s.Endpoint = "https://10.10.0.8:6443" }, false},
		{"other feature", func(s *ClusterSpec) { s.Features["traefik"] = &FeatureConfig{} }, false},
		{"disabled", func(s *ClusterSpec) { delete(s.Features, FeatureFlux) }, false},
		{"missing transfer", func(s *ClusterSpec) { s.FluxSyncTransfer = nil }, false},
		{"changed identity", func(s *ClusterSpec) { s.FluxSyncTransfer.SyncUID = "new" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := newSpec("old"), newSpec("new")
			tc.change(&b)
			if got := TransferredFluxOnly(a, b); got != tc.only {
				t.Fatalf("TransferredFluxOnly = %v", got)
			}
		})
	}
}
