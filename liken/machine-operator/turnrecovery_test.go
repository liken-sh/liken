package main

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestRetainLastRoleWhileFactsAreUnreadable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, staleLeaderNode())
		p.withdrawReboot(t)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		m, _ := rebootPass(t, p.reader)
		if m.Status.Role != api.RoleFollower {
			t.Fatal("setup")
		}
		if err := os.Rename(factsTree.Dir, factsTree.Dir+".bak"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Rename(factsTree.Dir+".bak", factsTree.Dir) })
		m, _ = rebootPass(t, p.reader)
		if m.Status.Role != api.RoleFollower {
			t.Errorf("role=%q, phase=%q, current=%+v", m.Status.Role, m.Status.Phase, api.FindCondition(m.Status.Conditions, "NodeCurrent"))
		}
	})
}

func TestPersonalRebootCanUseMatchingStageWithoutSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		if err := factsTree.WriteBootSlot("A"); err != nil {
			t.Fatal(err)
		}
		if err := factsTree.WriteVersion(machine.VersionStatus{Liken: "0.1.0"}); err != nil {
			t.Fatal(err)
		}
		storage := labFacts().Storage
		storage.SystemA.Backing, storage.SystemB.Backing = machine.BackingPartition, machine.BackingPartition
		if err := factsTree.WriteStorage(storage); err != nil {
			t.Fatal(err)
		}
		if err := settleSystemReleaseLifecycle(stateDir, slotFacts("0.1.0", "A"), nil); err != nil {
			t.Fatal(err)
		}
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		target := clusterWithTarget("0.2.0")
		c.Spec.Version, c.Spec.Releases = target.Spec.Version, target.Spec.Releases
		c.Spec.Releases.Source = ""
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}
		staged, _, err := machine.RenderSystemRelease("0.2.0", "B", c.Spec.Releases.Entry("0.2.0").Digest)
		if err != nil {
			t.Fatal(err)
		}
		if err := machine.SystemReleases(stateDir).WriteStaged(staged); err != nil {
			t.Fatal(err)
		}
		p.person.Spec.ApprovedHash = p.person.Spec.Hash
		if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		m, _ := rebootPass(t, p.reader)
		if got, err := machine.ReadRebootIntent(operatorRunDir); err != nil || got == nil {
			t.Fatalf("approval blocked with unchanged stage, version=%+v, personal reboot=%+v", api.FindCondition(m.Status.Conditions, "VersionConverged"), api.FindCondition(m.Status.Conditions, rebootRequestCondition))
		}
	})
}

func TestMissingProofOnEphemeralState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		facts := slotBackedFacts("0.1.0", "B")
		facts.Storage.MachineState.Backing = machine.BackingMemory
		f, requests := refusingFetcher(t)
		result := convergeSystemRelease(machine.SystemReleases(t.TempDir()), clusterWithTarget("0.2.0"), autoMachine(), facts, f, turnAwaiting, nil)
		snap := awaitSettled(f)
		if requests.Load() > 0 {
			t.Errorf("started fetch onto %s despite absent durable record: %+v", snap.fetch.slot, result.condition)
		}
	})
}

func TestNewBootIgnoresEarlierDrainDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prev := claimPassBoot
		t.Cleanup(func() { claimPassBoot = prev })
		claimPassBoot = time.Now().Add(-time.Minute)
		node := expiredDrainNode()
		delete(node["metadata"].(map[string]any)["annotations"].(map[string]any), cordonedAnnotation)
		p := newChangePass(t, node)
		p.client = testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch && r.URL.Path == nodesPath+"/node-1" {
				w.WriteHeader(http.StatusOK)
				return
			}
			p.server.ServeHTTP(w, r)
		}))
		m, _ := rebootPass(t, p.reader)
		got, err := machine.ReadRebootIntent(operatorRunDir)
		if err != nil || got != nil || !slices.Contains(p.server.Requests(), webEviction) {
			t.Errorf("first pass after new boot: reboot=%t err=%v eviction=%t, condition=%+v", got != nil, err, slices.Contains(p.server.Requests(), webEviction), api.FindCondition(m.Status.Conditions, rebootRequestCondition))
		}
	})
}

func TestReturningToTargetNeedsNoSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, store := passOnOtherSlot(t)
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		c.Spec.Version = "0.2.0"
		c.Spec.Releases.Source = ""
		raw, _, err := machine.RenderSystemRelease("0.2.0", "A", c.Spec.Releases.Entry("0.2.0").Digest)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.WriteProven(raw); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", body, nil); err != nil {
			t.Fatal(err)
		}
		m, _ := rebootPass(t, p.reader)
		if attempted, err := store.LoadAttempted(); err != nil || attempted == "" {
			t.Errorf("missing return request with target on proven slot: %+v", api.FindCondition(m.Status.Conditions, "VersionConverged"))
		}
	})
}

func TestMissingRoleDoesNotClearDemotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, staleLeaderNode())
		p.withdrawReboot(t)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		m, _ := rebootPass(t, p.reader)
		if m.Status.Role != api.RoleFollower {
			t.Fatal("setup")
		}
		if err := os.Rename(factsTree.Dir+"/role", factsTree.Dir+"/role.bak"); err != nil {
			t.Fatal(err)
		}
		m, _ = rebootPass(t, p.reader)
		c := api.FindCondition(m.Status.Conditions, "NodeCurrent")
		if c == nil || c.Status == api.ConditionTrue {
			t.Errorf("role=%q, phase=%q, current=%+v", m.Status.Role, m.Status.Phase, c)
		}
	})
}

func TestAnUnreadableHoldKeepsTheBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.person.Spec.Hold = true
		if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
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
		client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == kubernetes.DisruptionsPath {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			p.server.ServeHTTP(w, r)
		}))
		m, _ := rebootPass(t, &reader{client: client})
		check()
		if m.Status.Phase != api.PhaseUpdating {
			t.Errorf("phase=%s while hold is active, request=%+v, ops=%v", m.Status.Phase, api.FindCondition(m.Status.Conditions, rebootRequestCondition), p.server.Requests())
		}
	})
}
