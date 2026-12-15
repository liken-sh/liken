package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

func TestFluxProofCannotUseMissingFacts(t *testing.T) {
	live := clusterWithFeatures(cluster.FeatureFlux)
	if s := fluxSyncProof(live, nil, &fetcher{}); s == nil || s.Problem == "" || s.BootID != "" || s.CheckedID != "" {
		t.Fatalf("claimed a boot with missing facts: %+v", s)
	}
}

func TestFluxProofStopsOnUncertainStorageOrBoot(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*testing.T, *cluster.Cluster, *machine.MachineStatus)
	}{
		{"no boot identity", "boot ID", func(_ *testing.T, _ *cluster.Cluster, s *machine.MachineStatus) { s.Boot.Time = nil }},
		{"temporary storage", "machineState", func(_ *testing.T, _ *cluster.Cluster, s *machine.MachineStatus) {
			s.Storage.MachineState.Backing = machine.BackingMemory
		}},
		{"old fallback", "proven", func(_ *testing.T, _ *cluster.Cluster, s *machine.MachineStatus) { s.Boot.Slot = "B" }},
		{"malformed request", "request", func(_ *testing.T, c *cluster.Cluster, _ *machine.MachineStatus) { c.Spec.FluxSyncTransfer.ID = "" }},
		{"pending trial", "staged", func(t *testing.T, _ *cluster.Cluster, _ *machine.MachineStatus) {
			if err := machine.SystemReleases(stateDir).WriteStaged([]byte("unproven")); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable proof", "cannot be read", func(t *testing.T, _ *cluster.Cluster, _ *machine.MachineStatus) {
			path := filepath.Join(machine.SystemReleases(stateDir).Dir(), "proven.yaml")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"different proven digest", "running slot", func(t *testing.T, _ *cluster.Cluster, s *machine.MachineStatus) {
			raw, _, err := machine.RenderSystemRelease(s.Version.Liken, "A", "sha256:"+strings.Repeat("0", 64))
			if err != nil {
				t.Fatal(err)
			}
			if err := machine.SystemReleases(stateDir).WriteProven(raw); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				live, facts := payloadFixture(t)
				tc.change(t, live, facts)
				s := fluxSyncProof(live, facts, &fetcher{})
				if s == nil || s.RetiredID != "" || s.CheckedID != "" || !strings.Contains(s.Problem, tc.want) {
					t.Errorf("proof %+v, want %q", s, tc.want)
				}
			})
		})
	}
}

func TestFluxAcknowledgementLosesAuthorityWhenTheBootOrGuardsChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove func(*testing.T) error
	}{
		{"new boot", func(*testing.T) error { return factsTree.WriteBootTime(&testNow) }},
		{"lost slot guard", func(*testing.T) error {
			return os.Remove(filepath.Join(systemSlotDir("B"), machine.FluxSyncRetiredFile))
		}},
		{"unreadable acknowledgement", func(*testing.T) error {
			return os.WriteFile(filepath.Join(factsTree.Dir, "fluxSyncTransfer"), []byte("{"), 0644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				live, facts := payloadFixture(t)
				for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
					markFluxRetired(t, dir)
				}
				s := &machine.FluxSyncTransferStatus{BootID: machine.BootID(facts.Boot)}
				if err := factsTree.WriteFluxSyncTransfer(machine.FluxSyncAck{ID: fluxTransition, BootID: s.BootID}); err != nil {
					t.Fatal(err)
				}
				if err := tc.remove(t); err != nil {
					t.Fatal(err)
				}
				if reason := checkFluxAck(s, live); reason == "" || s.RetiredID != "" {
					t.Fatalf("trusted a stale acknowledgement: %+v", s)
				}
			})
		})
	}
}

func TestAdoptedFluxTransferAcceptsOnlyItsOwnRetiredBootWithoutANewSlotCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		live.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{ApprovedID: fluxTransition, ActiveID: fluxTransition, AdoptedID: fluxTransition}
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		m.Metadata.UID = "replacement"
		proof := &machine.FluxSyncTransferStatus{RetiredID: fluxTransition}
		if wait := fluxTransferWait(live, decisionCluster(), m, proof); wait != "" {
			t.Errorf("blocked a retired replacement: %s", wait)
		}
		proof.RetiredID = ""
		if wait := fluxTransferWait(live, decisionCluster(), m, proof); wait == "" {
			t.Error("allowed a new boot without matching retirement")
		}
		if wait := fluxTransferWait(live, live, m, nil); wait != "" {
			t.Errorf("blocked a later edit: %s", wait)
		}
		if wait := fluxTransferWait(decisionCluster(), live, m, nil); wait == "" {
			t.Error("allowed removing a committed transfer")
		}
		m.Spec.Storage.SystemB = nil
		if wait := fluxTransferWait(live, decisionCluster(), m, proof); !strings.Contains(wait, "systemB") {
			t.Errorf("lost the storage guard: %s", wait)
		}
	})
}
