package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestAnIncompleteLoadAllowsAWaitingTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, readyNode())
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		m.Status.Conditions = api.RemoveCondition(m.Status.Conditions, machine.RebootApprovedCondition)
		if _, err = p.writeStatus(m, &m.Status); err != nil {
			t.Fatal(err)
		}
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		c.Status.RebootTurns = nil
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "missing") })
		m, _ = rebootPass(t, p.reader)
		intent, err := machine.TakeModulesIntent(operatorRunDir)
		if intent == nil || err != nil {
			t.Fatal(intent, err)
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(m.Status.Boot), RequestedHash: intent.ManifestHash, ObservedHash: intent.ManifestHash, Outcome: machine.ModuleLoadIncomplete}); err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPass(t, p.reader)
		if m.Status.Phase == api.PhaseUpdating {
			t.Errorf("Machine unavailable for personal reboot after incomplete load, spec %v, request %v", api.FindCondition(m.Status.Conditions, "SpecConverged"), api.FindCondition(m.Status.Conditions, rebootRequestCondition))
		}
	})
}

func TestAnEarlierLoadCanStillBeWritingFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, bootID := livePass(t, []string{"one"}, nil)
		m1 := labMachine().Spec
		m1.RebootPolicy = machine.RebootAuto
		m1.Modules = []string{"one"}
		m1.ModuleParameters = map[string]string{"one.x": "7"}
		_, hash1, err := renderManifest("node-1", m1)
		if err != nil {
			t.Fatal(err)
		}
		m2 := m1
		m2.NodeLabels = map[string]string{"env": "lab"}
		raw2, hash2, err := renderManifest("node-1", m2)
		if err != nil {
			t.Fatal(err)
		}
		if hash1 == hash2 {
			t.Fatal("fixture must differ")
		}
		changeMachine(t, r, func(s *machine.MachineSpec) { *s = m2 })
		if err = machineFiles.store.WriteStaged(raw2); err != nil {
			t.Fatal(err)
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: bootID, RequestedHash: hash1, ObservedHash: hash1, Outcome: machine.ModuleLoadWriteFailed}); err != nil {
			t.Fatal(err)
		}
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
		p.apply(r, m, facts, nil, nil, turnStandalone, nil, &disruptions{out: out}, claimPassBoot)
		if request, err := machine.ReadRebootIntent(operatorRunDir); err != nil || request != nil {
			t.Errorf("Unfinished M1 parameter facts produced a false reboot for M2 %v, %v, %v", request, err, p.docs[0].condition)
		}
	})
}

func TestAQueuedLoadCannotBlockRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "three") })
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		raw, h, err := renderManifest(m.Metadata.Name, m.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if err = machineFiles.store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}), RequestedHash: h, ObservedHash: h, Outcome: machine.ModuleLoadPending}); err != nil {
			t.Fatal(err)
		}
		if err = machine.WriteModulesIntent(operatorRunDir, &machine.ModulesIntent{ManifestHash: h}); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, p.reader)
		time.Sleep(12 * time.Minute)
		rebootPass(t, p.reader)
		m, _ = rebootPass(t, p.reader)
		if req, err := machine.ReadRebootIntent(operatorRunDir); err != nil || req == nil {
			t.Errorf("queued module masked recovery: %v %v", err, api.FindCondition(m.Status.Conditions, rebootRequestCondition))
		}
	})
}

func TestAFailedRestartWriteCannotBlockRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, "")
		p.requestRecovery(t)
		rebootPass(t, p.reader)
		time.Sleep(12 * time.Minute)
		rebootPass(t, p.reader)
		m, _ := rebootPass(t, p.reader)
		if req, err := machine.ReadRebootIntent(operatorRunDir); err != nil || req == nil {
			t.Errorf("failed render recovery: %v %v %v", err, api.FindCondition(m.Status.Conditions, rebootRequestCondition), api.FindCondition(m.Status.Conditions, k3sRestartSettledCondition))
		}
	})
}

func TestAnIncompleteLoadReleasesAFinishedTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, readyNode())
		p.withdrawReboot(t)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "missing") })
		rebootPass(t, p.reader)
		if err := machine.TakeRestartIntent(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		staged, err := machine.ClusterManifests(stateDir).LoadStaged()
		if err != nil {
			t.Fatal(err)
		}
		runningClusterPath = seedFile(t, string(staged))
		if err = factsTree.WriteBootClusterManifest(machine.ManifestSourceStaged, machine.ManifestHash(staged)); err != nil {
			t.Fatal(err)
		}
		if err = machine.ClearRestartInProgress(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		m, _ := rebootPass(t, p.reader)
		intent, err := machine.TakeModulesIntent(operatorRunDir)
		if intent == nil || err != nil {
			t.Fatal(intent, err)
		}
		if err = factsTree.WriteModules([]machine.ModuleStatus{{Name: "missing", State: machine.ModuleMissing}}); err != nil {
			t.Fatal(err)
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(m.Status.Boot), RequestedHash: intent.ManifestHash, ObservedHash: intent.ManifestHash, Outcome: machine.ModuleLoadIncomplete}); err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPass(t, p.reader)
		if m.Status.Phase == api.PhaseUpdating && granted(m) {
			t.Errorf("finished turn unreclaimable after incomplete load, requests %v, spec %v, restart %v", m.Status.Pending, api.FindCondition(m.Status.Conditions, "SpecConverged"), api.FindCondition(m.Status.Conditions, "ClusterConverged"))
		}
	})
}

func TestARecoveryHoldKeepsTheBudgetAfterAPolicyChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.person.Spec.Hold = true
		if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "three") })
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		raw, h, err := renderManifest(m.Metadata.Name, m.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if err = machineFiles.store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}), RequestedHash: h, ObservedHash: h, Outcome: machine.ModuleLoadPending}); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check()
		requests, err := p.requests("node-1")
		if err != nil {
			t.Fatal(err)
		}
		person := requestForBoot(requests, p.person.Spec.Hash)
		if person == nil || !person.Held() {
			t.Fatal("expected Held")
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		p.server.Forget()
		m, _ = rebootPass(t, p.reader)
		check()
		if m.Status.Phase != api.PhaseUpdating {
			t.Errorf("phase=%s while hold is active, request=%+v, ops=%v", m.Status.Phase, api.FindCondition(m.Status.Conditions, rebootRequestCondition), p.server.Requests())
		}
	})
}
