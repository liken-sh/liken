package main

import (
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

func writeDriverManifest(t *testing.T, write func([]byte) error, modules ...string) string {
	t.Helper()
	m := labMachine()
	m.Spec.Modules = modules
	raw, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(raw); err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestRevertingAPartialLoadStagesTheRemoval(t *testing.T) {
	// Init keeps the original Staged source in boot/manifest after
	// the operator has promoted a network trial.
	for _, source := range []machine.ManifestSource{machine.ManifestSourceProven, machine.ManifestSourceStaged} {
		t.Run(string(source), func(t *testing.T) {
			m, facts := labMachine(), labFacts()
			store := machine.MachineManifests(t.TempDir())
			facts.Boot.ManifestSource = source
			facts.Boot.ManifestHash = writeDriverManifest(t, store.WriteProven)
			requested := writeDriverManifest(t, store.WriteStaged, "loop", "missing")
			facts.Boot.Time = &claimPassBoot
			load := &machine.ModuleLoad{BootID: machine.BootID(facts.Boot), RequestedHash: requested, ObservedHash: requested, Outcome: machine.ModuleLoadIncomplete}
			facts.Boot.Modules = []string{"loop"}

			d := readDocument(store, "Machine", "SpecConverged", nil)
			d.decideMachine(m, facts, load, turnStandalone)
			d.prepare(&passOutcome{})

			if d.err != nil || d.condition.Reason != "RebootPending" || d.pending == nil || d.requestReboot {
				t.Fatalf("reverting an addition gave %+v, want a pending removal under Manual", d)
			}
			if got, err := store.LoadStaged(); err != nil || machine.ManifestHash(got) != facts.Boot.ManifestHash {
				t.Fatalf("stage after the revert was %q, %v, want the original manifest", got, err)
			}
		})
	}
}

func TestKeepingTheRunningOrderAfterALiveLoad(t *testing.T) {
	m, facts := labMachine(), labFacts()
	store := machine.MachineManifests(t.TempDir())
	facts.Boot.ManifestHash = writeDriverManifest(t, store.WriteProven, "new", "old")
	writeDriverManifest(t, store.WriteStaged, "new", "old")
	facts.Boot.Modules = []string{"old", "new"}
	m.Spec.Modules = facts.Boot.Modules
	_, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}

	d := readDocument(store, "Machine", "SpecConverged", nil)
	d.decideMachine(m, facts, nil, turnStandalone)
	d.prepare(&passOutcome{})

	if d.err != nil || d.condition.Reason != "StagedForNextBoot" || d.pending != nil {
		t.Fatalf("changing the order to match the live load gave %+v, want a stage without a turn", d)
	}
	if got, err := store.LoadStaged(); err != nil || machine.ManifestHash(got) != hash {
		t.Errorf("stage after reordering was %q, %v, want the running order", got, err)
	}
}

func TestAMatchingManifestCannotLoopOnAnUnexplainedDriver(t *testing.T) {
	m, facts := labMachine(), labFacts()
	m.Spec.RebootPolicy = machine.RebootAuto
	_, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	facts.Boot.ManifestHash = hash
	facts.Boot.Modules = []string{"extra"}
	c := decideConvergence(m, facts, nil, "", turnGranted)
	if c.condition.Reason != "BootMismatch" || c.requestReboot || c.stage {
		t.Fatalf("reboot loop on the same hash: %+v", c)
	}
}
