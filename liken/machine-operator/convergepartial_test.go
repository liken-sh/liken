package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

func livePass(t *testing.T, modules []string, outcomes []machine.ModuleStatus) (*reader, string) {
	t.Helper()
	prepareReboot(t)
	facts := labFacts()
	facts.Boot.Time = &claimPassBoot
	facts.Boot.Modules = modules
	facts.Modules = outcomes
	factsTree = writeFacts(t, facts)
	if err := factsTree.WriteBootNetwork(facts.Boot.Network); err != nil {
		t.Fatal(err)
	}
	return &reader{client: testClient(t, newPassAPI())}, machine.BootID(facts.Boot)
}

func TestWithdrawingAFailedLiveAdditionClearsItsError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, bootID := livePass(t, nil, []machine.ModuleStatus{{Name: "typo", State: machine.ModuleMissing, Message: "not found"}})
		changeMachine(t, r, func(s *machine.MachineSpec) { *s = labMachine().Spec })
		bad := labMachine().Spec
		bad.Modules = []string{"typo"}
		raw, hash, err := renderManifest("node-1", bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := machineFiles.store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		if err := factsTree.WriteModuleLoad(machine.ModuleLoad{RequestedHash: hash, ObservedHash: hash, BootID: bootID, Outcome: machine.ModuleLoadIncomplete}); err != nil {
			t.Fatal(err)
		}
		m, _ := rebootPass(t, r)
		cond := api.FindCondition(m.Status.Conditions, "ModulesLoaded")
		if cond == nil || cond.Status != api.ConditionTrue || len(m.Status.Modules) != 0 {
			t.Fatalf("withdrawing a typo left %+v and %+v, want no errors or modules", cond, m.Status.Modules)
		}
	})
}

func TestAPartialLiveLoadCannotRequestARebootBetweenFactWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, bootID := livePass(t, []string{"one"}, nil)
		desired := labMachine().Spec
		desired.RebootPolicy = machine.RebootAuto
		desired.Modules = []string{"one", "missing"}
		desired.ModuleParameters = map[string]string{"one.x": "7"}
		changeMachine(t, r, func(s *machine.MachineSpec) { *s = desired })
		m, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		raw, hash, err := renderManifest("node-1", desired)
		if err != nil {
			t.Fatal(err)
		}
		if err := machineFiles.store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		load := machine.ModuleLoad{RequestedHash: hash, ObservedHash: hash, BootID: bootID, Outcome: machine.ModuleLoadPending}
		if err := factsTree.WriteModuleLoad(load); err != nil {
			t.Fatal(err)
		}
		sampled, err := factsTree.Read()
		if err != nil {
			t.Fatal(err)
		}
		if err := factsTree.WriteBootModuleParameters(desired.ModuleParameters); err != nil {
			t.Fatal(err)
		}
		load.Outcome = machine.ModuleLoadIncomplete
		if err := factsTree.WriteModuleLoad(load); err != nil {
			t.Fatal(err)
		}
		p := proposals{bootID: bootID}
		out := &passOutcome{}
		p.machine(m, sampled, nil, turnStandalone, out)
		p.apply(r, m, sampled, nil, nil, turnStandalone, nil, &disruptions{out: out}, claimPassBoot)
		if reboot, err := machine.ReadRebootIntent(operatorRunDir); err != nil || reboot != nil {
			t.Fatalf("requested %+v while boot/moduleParameters already shows one.x=7, condition %s err %v", reboot, p.docs[0].condition.Message, err)
		}
	})
}

func TestAnActionWaitsForAllTheLiveLoadFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(machine.FactsTree) error
	}{
		{"modules", func(tree machine.FactsTree) error { return tree.WriteBootModules([]string{"loop"}) }},
		{"parameters", func(tree machine.FactsTree) error {
			return tree.WriteBootModuleParameters(map[string]string{"loop.max_part": "8"})
		}},
		{"serial declarations", func(tree machine.FactsTree) error {
			return tree.WriteBootSerio([]machine.SerioAttachment{{Protocol: "pulse8-cec"}})
		}},
		{"result", func(tree machine.FactsTree) error {
			return tree.WriteModuleLoad(machine.ModuleLoad{
				BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}), RequestedHash: "requested", Outcome: machine.ModuleLoadIncomplete,
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, bootID := livePass(t, nil, nil)
				changeMachine(t, r, func(s *machine.MachineSpec) {
					*s = labMachine().Spec
					s.RebootPolicy = machine.RebootAuto
					s.Rlimits = map[string]string{"nofile": "1048576"}
				})
				m, err := r.machine("node-1")
				if err != nil {
					t.Fatal(err)
				}
				facts, err := factsTree.Read()
				if err != nil {
					t.Fatal(err)
				}
				p := proposals{bootID: bootID}
				out := &passOutcome{}
				p.machine(m, facts, nil, turnStandalone, out)
				if err := tc.change(factsTree); err != nil {
					t.Fatal(err)
				}
				p.apply(r, m, facts, nil, nil, turnStandalone, nil, &disruptions{out: out}, claimPassBoot)

				if reboot, err := machine.ReadRebootIntent(operatorRunDir); err != nil || reboot != nil || p.docs[0].condition.Reason != "InputsChanged" {
					t.Fatalf("after the load changed, found intent %v, error %v and condition %+v, want a fresh comparison", reboot, err, p.docs[0].condition)
				}
			})
		})
	}
}
