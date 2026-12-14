package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func waitingRestart(t *testing.T, state machine.K3sRestartState) changePass {
	t.Helper()
	p := newChangePass(t, expiredDrainNode())
	p.awaitRestart(t, state)
	return p
}

func (p changePass) awaitRestart(t *testing.T, state machine.K3sRestartState) {
	t.Helper()
	p.withdrawReboot(t)
	if err := factsTree.WriteRestartProtocol(); err != nil {
		t.Fatal(err)
	}
	check := observeIntents(t)
	rebootPass(t, p.reader)
	check("restart-intent.yaml")
	if err := machine.TakeRestartIntent(operatorRunDir); err != nil {
		t.Fatal(err)
	}
	check(machine.RestartInProgressFile)
	if err := factsTree.WriteK3sRestart(machine.K3sRestart{State: state}); err != nil {
		t.Fatal(err)
	}
}

func (p changePass) requestRecovery(t *testing.T) {
	t.Helper()
	p.person.Metadata.ResourceVersion = ""
	if err := writeRequest(p.client, http.MethodPost, kubernetes.DisruptionsPath, &p.person); err != nil {
		t.Fatal(err)
	}
}

func TestAPersonalRebootCanRecoverAStuckRestart(t *testing.T) {
	for _, state := range []machine.K3sRestartState{machine.K3sRestartWaiting, machine.K3sRestartDidNotStop} {
		t.Run(string(state), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := waitingRestart(t, state)
				check := observeIntents(t)
				time.Sleep(11 * time.Minute)
				p.requestRecovery(t)

				rebootPass(t, p.reader)
				time.Sleep(6 * time.Minute)
				rebootPass(t, p.reader)
				rebootPass(t, p.reader)

				check("reboot-intent.yaml")
				if got := readStagedHash(machine.ClusterManifests(stateDir)); got != machine.ManifestHash(clusterDocument(t, "metrics-server")) {
					t.Errorf("Cluster stage = %q, want the restart's original inputs", got)
				}
			})
		})
	}
}

func TestARecoveryRebootCannotArmASupersededRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartDidNotStop)
		p.requestRecovery(t)
		store := machine.SystemReleases(stateDir)
		raw, hash, err := machine.RenderSystemRelease("old", "B", "sha256:unused")
		if err != nil {
			t.Fatal(err)
		}
		if err = store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		m, _ := rebootPass(t, p.reader)

		check()
		if got := readStagedHash(store); got != hash {
			t.Errorf("release stage changed to %q during recovery", got)
		}
		if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "StagingFailed" {
			t.Errorf("reboot condition = %+v, want a blocked stage", c)
		}
	})
}

func TestAPersonalRebootCanRecoverAHungModuleLoad(t *testing.T) {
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
		check := observeIntents(t)

		rebootPass(t, p.reader)
		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
		if got := readStagedHash(machineFiles.store); got != h {
			t.Errorf("spec = %q, want %.12s", got, h)
		}
		if got := readStagedHash(machine.ClusterManifests(stateDir)); got != "" {
			t.Errorf("new Cluster stage %q during recovery", got)
		}
	})
}

func TestBusyHostRetainsTheGenerationItCompared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartWaiting)
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		prior := api.FindCondition(m.Status.Conditions, "SpecConverged")
		if prior == nil || prior.Status != api.ConditionTrue {
			t.Fatalf("fixture %+v", prior)
		}
		m.Metadata.Generation++
		m.Spec.Rlimits = map[string]string{"nofile": "1048576"}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.MachinesPath+"/node-1", raw, nil); err != nil {
			t.Fatal(err)
		}

		m, _ = rebootPass(t, p.reader)

		c := api.FindCondition(m.Status.Conditions, "SpecConverged")
		if c == nil || c.ObservedGeneration != prior.ObservedGeneration || m.Status.ObservedGeneration != prior.ObservedGeneration {
			t.Errorf("SpecConverged = %+v, status generation = %d, want generation %d", c, m.Status.ObservedGeneration, prior.ObservedGeneration)
		}
	})
}

func TestAMissingProtocolCannotHideAnActiveRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.withdrawReboot(t)
		p.declareCredentials(t)
		rebootPass(t, p.reader)
		if err := machine.TakeRestartIntent(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		store := machine.RegistryCredentialsStore(stateDir)
		h := readStagedHash(store)
		if h == "" {
			t.Fatal("no credentials staged")
		}
		if err := p.client.RequestJSON(http.MethodDelete, kubernetes.RegistryCredentialsSecretPath, nil, nil); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		rebootPass(t, p.reader)

		if now := readStagedHash(store); now != h {
			t.Errorf("reserved bytes changed from %q to %q", h, now)
		}
		check()
	})
}

func TestAManualRecoveryNamesTheBootAndKeepsTheRestartInputs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartWaiting)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		p.requestRecovery(t)
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		c.Spec.Features = nil
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		m, _ := rebootPass(t, p.reader)

		check()
		if !slices.ContainsFunc(m.Status.Pending, func(entry machine.PendingDisruption) bool {
			return entry.Condition == rebootRequestCondition && entry.Hash == p.person.Spec.Hash
		}) {
			t.Fatalf("no pending reboot for this boot in %+v", m.Status.Pending)
		}
		requests, err := p.requests("node-1")
		if err != nil {
			t.Fatal(err)
		}
		d := requestForBoot(requests, p.person.Spec.Hash)
		if d == nil {
			t.Fatal("no open request for this boot")
		}
		d.Spec.ApprovedHash = d.Spec.Hash
		if err = writeRequest(p.client, http.MethodPut, requestPath(d.Metadata.Name), d); err != nil {
			t.Fatal(err)
		}

		rebootPass(t, p.reader)
		time.Sleep(6 * time.Minute)
		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
		if got := readStagedHash(machine.ClusterManifests(stateDir)); got != machine.ManifestHash(clusterDocument(t, "metrics-server")) {
			t.Errorf("Cluster stage = %q, want the restart's original inputs", got)
		}
	})
}

func TestARecoveryRebootRefusesAnInvalidModuleStage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		raw := []byte("invalid")
		if err := machineFiles.store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		hash := machine.ManifestHash(raw)
		if err := factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}), RequestedHash: hash, ObservedHash: hash, Outcome: machine.ModuleLoadPending}); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		m, _ := rebootPass(t, p.reader)

		check()
		if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "StagingFailed" {
			t.Errorf("reboot condition = %+v, want a blocked stage", c)
		}
	})
}

func TestAHungLoadCanGetATurnForRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, readyNode())
		p.withdrawReboot(t)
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
		c.Spec.Leaders = append(c.Spec.Leaders, "node-2")
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "three") })
		m, _ = rebootPass(t, p.reader)
		intent, err := machine.TakeModulesIntent(operatorRunDir)
		if err != nil || intent == nil || granted(m) {
			t.Fatalf("load without a turn = %+v, %v, granted = %t", intent, err, granted(m))
		}
		if err = factsTree.WriteModuleLoad(machine.ModuleLoad{BootID: machine.BootID(m.Status.Boot), RequestedHash: intent.ManifestHash, ObservedHash: intent.ManifestHash, Outcome: machine.ModuleLoadPending}); err != nil {
			t.Fatal(err)
		}
		p.requestRecovery(t)
		check := observeIntents(t)

		m, _ = rebootPass(t, p.reader)

		check()
		if m.Status.Phase != api.PhaseUpdatePending {
			t.Errorf("phase = %v, want UpdatePending while the recovery waits for a turn", m.Status.Phase)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		m, _ = rebootPass(t, p.reader)
		if len(m.Status.Pending) != 2 || m.Status.Pending[0].Condition != rebootRequestCondition {
			t.Errorf("pending = %+v, want the recovery first so the CLI can approve it", m.Status.Pending)
		}
	})
}
