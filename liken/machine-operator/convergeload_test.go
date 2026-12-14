package main

import (
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

func TestAPartiallyAppliedSubsetSurvivesTheNextBoot(t *testing.T) {
	m := labMachine()
	facts := labFacts()
	store := machine.MachineManifests(t.TempDir())
	facts.Boot.ManifestHash = writeDriverManifest(t, store.WriteProven)
	writeDriverManifest(t, store.WriteStaged, "loop", "missing")
	facts.Boot.Modules = []string{"loop"}
	m.Spec.Modules = []string{"loop"}
	_, want, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	d := readDocument(store, "Machine", "SpecConverged", nil)
	d.decideMachine(m, facts, nil, turnStandalone)
	d.prepare(&passOutcome{})
	if d.err != nil || d.condition.Reason != "StagedForNextBoot" || d.pending != nil || d.requestReboot || d.requestLoad {
		t.Fatalf("keeping only the working driver gave %+v, want a stage without a turn", d)
	}
	staged, err := store.LoadStaged()
	if err != nil || machine.ManifestHash(staged) != want {
		t.Fatalf("staged Machine was %q, %v, want only the working subset", staged, err)
	}
	next := readDocument(store, "Machine", "SpecConverged", nil)
	next.decideMachine(m, facts, nil, turnStandalone)
	if next.stage || next.withdraw || next.condition.Reason != "StagedForNextBoot" {
		t.Errorf("a second comparison gave %+v, want the same stage left alone", next)
	}
}

func prepareLiveStage(t *testing.T) (*machine.Machine, []byte, string) {
	t.Helper()
	isolatePass(t)
	m := labMachine()
	facts := labFacts()
	facts.Boot.Time = &claimPassBoot
	facts.Boot.Modules = []string{"loop"}
	m.Spec.Modules = facts.Boot.Modules
	factsTree = writeFacts(t, facts)
	if err := factsTree.WriteBootNetwork(facts.Boot.Network); err != nil {
		t.Fatal(err)
	}
	raw, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := machineFiles.store.WriteStaged(raw); err != nil {
		t.Fatal(err)
	}
	return m, raw, hash
}

func prepareFreshMachinePass(t *testing.T, m *machine.Machine) document {
	t.Helper()
	facts, err := factsTree.Read()
	if err != nil {
		t.Fatal(err)
	}
	p := proposals{}
	out := &passOutcome{}
	p.machine(m, facts, nil, turnStandalone, out)
	d := p.docs[0]
	d.prepare(out)
	if d.err != nil {
		t.Fatal(d.err)
	}
	return d
}

func TestAReplacementPodLeavesLiveProofAlone(t *testing.T) {
	for _, outcome := range []machine.ModuleLoadOutcome{machine.ModuleLoadPending, machine.ModuleLoadWriteFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			m, raw, hash := prepareLiveStage(t)
			load := machine.ModuleLoad{BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}), RequestedHash: hash, ObservedHash: hash, Outcome: outcome}
			if err := factsTree.WriteModuleLoad(load); err != nil {
				t.Fatal(err)
			}
			prepareFreshMachinePass(t, m)
			d := prepareFreshMachinePass(t, m)
			if got, err := machineFiles.store.LoadStaged(); err != nil || machine.ManifestHash(got) != hash || d.condition.Reason != "HostBusy" {
				t.Fatalf("while waiting for %s the stage was %q, %v with condition %+v, want it kept", outcome, got, err, d.condition)
			}
			if err := machineFiles.store.WriteProven(raw); err != nil {
				t.Fatal(err)
			}
			if err := factsTree.WriteBootManifest(machine.ManifestSourceProven, hash); err != nil {
				t.Fatal(err)
			}
			if err := factsTree.ClearModuleLoad(); err != nil {
				t.Fatal(err)
			}
			d = prepareFreshMachinePass(t, m)
			if got, err := machineFiles.store.LoadStaged(); err != nil || got != nil || d.condition.Reason != "Converged" {
				t.Fatalf("after proof the stage was %q, %v with condition %+v, want it withdrawn", got, err, d.condition)
			}
		})
	}
}

func TestAnEditAfterLiveProofStaysStaged(t *testing.T) {
	m, raw, hash := prepareLiveStage(t)
	if err := machineFiles.store.WriteProven(raw); err != nil {
		t.Fatal(err)
	}
	if err := factsTree.WriteBootManifest(machine.ManifestSourceProven, hash); err != nil {
		t.Fatal(err)
	}
	m.Spec.Rlimits = map[string]string{"nofile": "1048576"}
	next, want, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := machineFiles.store.WriteStaged(next); err != nil {
		t.Fatal(err)
	}

	d := prepareFreshMachinePass(t, m)

	if got, err := machineFiles.store.LoadStaged(); err != nil || machine.ManifestHash(got) != want || d.condition.Reason != "RebootPending" {
		t.Errorf("stage after a limit edit was %q, %v with condition %+v, want the limit pending", got, err, d.condition)
	}
	if got, err := machineFiles.store.LoadProven(); err != nil || machine.ManifestHash(got) != hash {
		t.Errorf("proven after the edit was %q, %v, want the live load", got, err)
	}
}

func TestSeedPartialLoad(t *testing.T) {
	m, f := labMachine(), labFacts()
	store := machine.MachineManifests(t.TempDir())
	seedBytes, seed, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	old := machineFiles.manifest
	t.Cleanup(func() { machineFiles.manifest = old })
	machineFiles.manifest = seedFile(t, string(seedBytes))
	f.Boot.ManifestHash = seed
	f.Boot.ManifestSource = machine.ManifestSourceSeed
	writeDriverManifest(t, store.WriteStaged, "loop", "missing")
	f.Boot.Modules = []string{"loop"}
	m.Spec.Modules = []string{"loop"}
	_, hash, err := renderManifest(m.Metadata.Name, m.Spec)
	if err != nil {
		t.Fatal(err)
	}
	d := readDocument(store, "Machine", "SpecConverged", nil)
	d.decideMachine(m, f, nil, turnStandalone)
	d.prepare(&passOutcome{})
	if stage := readStagedHash(store); stage != hash {
		t.Errorf("After seed proof failed, keeping the working subset lost the only persisted copy: stage=%q, condition=%+v", stage, d.condition)
	}
}
