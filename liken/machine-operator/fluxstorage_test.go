package main

import (
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

func withSystemSlots(spec machine.StorageSpec) machine.StorageSpec {
	spec.SystemA = &machine.StorageRole{Device: "/dev/vda", Size: "1Gi"}
	spec.SystemB = &machine.StorageRole{Device: "/dev/vda", Size: "1Gi"}
	return spec
}

func TestFluxSyncRetirementProtectsEveryStorageRoleItNeeds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		protect func(*testing.T, *machine.Machine)
		remove  func(*machine.StorageSpec)
	}{
		{"decision", func(t *testing.T, _ *machine.Machine) { markFluxRetired(t, stateDir) }, func(s *machine.StorageSpec) { s.SystemA = nil }},
		{"surviving slot", func(t *testing.T, _ *machine.Machine) { markFluxRetired(t, systemSlotDir("A")) }, func(s *machine.StorageSpec) { s.SystemB = nil }},
		{"other guard", func(t *testing.T, _ *machine.Machine) { markFluxRetired(t, systemSlotDir("B")) }, func(s *machine.StorageSpec) { s.MachineState = nil }},
		{"published proof", func(_ *testing.T, m *machine.Machine) {
			m.Status.FluxSyncTransfer = &machine.FluxSyncTransferStatus{RetiredID: fluxTransition}
		}, func(s *machine.StorageSpec) { s.SystemB = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatePass(t)
			installFluxSlots(t, fluxRelease("0.1.0"), fluxRelease("0.2.0"))
			facts := labFacts()
			facts.Boot.Storage = withSystemSlots(facts.Boot.Storage)
			facts.Storage.SystemA.Backing = machine.BackingPartition
			facts.Storage.SystemB.Backing = machine.BackingPartition
			m := labMachine()
			m.Spec.Storage = withSystemSlots(m.Spec.Storage)
			tc.remove(&m.Spec.Storage)
			_, hash, err := renderManifest(m.Metadata.Name, m.Spec)
			if err != nil {
				t.Fatal(err)
			}
			tc.protect(t, m)
			c := decideConvergence(m, facts, nil, "", turnGranted)
			if c.stage || c.requestReboot || c.condition.Reason != "StagingRejected" {
				t.Errorf("allowed storage removal: %+v", c.condition)
			}
			if old := decideConvergence(m, facts, nil, hash, turnGranted); !old.withdraw {
				t.Fatal("kept a stage that removes retirement storage")
			}
		})
	}
}

func TestFluxSyncRetirementStillAllowsSlotGrowth(t *testing.T) {
	isolatePass(t)
	markFluxRetired(t, stateDir)
	facts := labFacts()
	facts.Boot.Storage = withSystemSlots(facts.Boot.Storage)
	facts.Storage.SystemA.Backing = machine.BackingPartition
	facts.Storage.SystemB.Backing = machine.BackingPartition
	m := labMachine()
	m.Spec.Storage = withSystemSlots(m.Spec.Storage)
	m.Spec.Storage.SystemB.Size = "2Gi"
	if c := decideConvergence(m, facts, nil, "", turnGranted); !c.stage {
		t.Fatalf("growth blocked: %+v", c.condition)
	}
}
