package main

// A whole pass on a granted turn writes the Machine before it drains
// the Node or writes an intent (turn.go). These tests run reconcile, so
// they fail when a step of the pass that can reboot the machine does
// not go through the pass's turnClaim.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

var claimPassBoot = time.Date(2026, 7, 6, 11, 0, 0, 0, time.UTC)

// endingTurnAPI serves follower node-1 with its grant and its entry.
// node-1's Node still has the control-plane label, so the pass demotes
// it, and a person has requested a reboot of this boot. The pod web
// runs on the Node, so a drain evicts it. cluster-operator removes the
// grant just after the pass reads the Cluster for its turn.
type endingTurnAPI struct {
	fake  *fakeapi.Server
	ended bool
}

func newEndingTurnAPI(t *testing.T) *endingTurnAPI {
	t.Helper()
	return &endingTurnAPI{fake: newGrantedTurnAPI(t, staleLeaderNode())}
}

func staleLeaderNode() map[string]any {
	node := readyNode()
	node["metadata"].(map[string]any)["labels"] = map[string]any{"node-role.kubernetes.io/control-plane": "true"}
	return node
}

func newGrantedTurnAPI(t *testing.T, nodes ...map[string]any) *fakeapi.Server {
	t.Helper()
	m := machine.Machine{APIVersion: api.APIVersion, Kind: "Machine", Metadata: api.ObjectMeta{Name: "node-1", Generation: 3}}
	m.Spec.RebootPolicy = machine.RebootAuto
	m.Status.Phase = api.PhaseUpdatePending
	m.Status.Conditions = []api.Condition{
		{Type: machine.RebootApprovedCondition, Status: api.ConditionTrue, Reason: "DisruptionBudgetAllows", LastTransitionTime: testNow},
		{Type: "NodeHealthy", Status: api.ConditionTrue, Reason: "KubeletReady", ObservedGeneration: 2, LastTransitionTime: testNow},
	}
	lab := cluster.Cluster{APIVersion: api.APIVersion, Kind: "Cluster", Metadata: api.ObjectMeta{Name: "lab"}}
	lab.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-1", MachineResourceVersion: "1", Since: testNow}}
	boot := machine.BootID(machine.BootStatus{Time: &claimPassBoot})
	request := disruption.New(disruption.RebootRequestName("node-1", boot), &m,
		disruption.Spec{Machine: "node-1", Requester: "kubernetes-admin", Kind: disruption.KindReboot, Hash: boot})
	object := fakeapi.Object
	fake := fakeapi.New(map[string]*fakeapi.Collection{
		kubernetes.MachinesPath:                   {APIVersion: api.APIVersion, Kind: "Machine", Items: []map[string]any{toObject(t, m)}},
		kubernetes.ClustersPath:                   {APIVersion: api.APIVersion, Kind: "Cluster", Items: []map[string]any{toObject(t, lab)}},
		kubernetes.DisruptionsPath:                {APIVersion: api.APIVersion, Kind: "Disruption", Items: []map[string]any{toObject(t, request)}},
		"/api/v1/nodes":                           {APIVersion: "v1", Kind: "Node", Items: nodes},
		"/api/v1/namespaces/liken-system/secrets": {APIVersion: "v1", Kind: "Secret"},
		"/api/v1/pods": {APIVersion: "v1", Kind: "Pod", Items: []map[string]any{
			object("v1", "Pod", "default", "web", map[string]any{"spec": map[string]any{"nodeName": "node-1"}}),
		}},
		"/api/v1/namespaces/liken-system/pods":                        {APIVersion: "v1", Kind: "Pod"},
		"/apis/policy/v1/poddisruptionbudgets":                        {APIVersion: "policy/v1", Kind: "PodDisruptionBudget"},
		kubernetes.ResourceSlicesPath:                                 {APIVersion: "resource.k8s.io/v1", Kind: "ResourceSlice"},
		"/apis/coordination.k8s.io/v1/namespaces/liken-system/leases": {APIVersion: "coordination.k8s.io/v1", Kind: "Lease"},
	})
	fake.CheckVersions()
	return fake
}

func (e *endingTurnAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.fake.ServeHTTP(w, r)
	if r.Method == http.MethodGet && r.URL.Path == kubernetes.ClustersPath+"/lab" && !e.ended {
		e.ended = true
		e.removeGrant()
	}
}

// removeGrant writes node-1's status without the grant, as
// cluster-operator does when it ends a turn.
func (e *endingTurnAPI) removeGrant() {
	read := httptest.NewRecorder()
	e.fake.ServeHTTP(read, httptest.NewRequest(http.MethodGet, kubernetes.MachinesPath+"/node-1", nil))
	var m map[string]any
	_ = json.Unmarshal(read.Body.Bytes(), &m)
	delete(m["status"].(map[string]any), "conditions")
	body, _ := json.Marshal(m)
	e.fake.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodPut, kubernetes.MachinesPath+"/node-1/status", bytes.NewReader(body)))
}

func TestAPassWhoseTurnEndedNeitherDrainsNorReboots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		factsTree = writeFacts(t, &machine.MachineStatus{Role: api.RoleFollower, Boot: machine.BootStatus{Time: &claimPassBoot}})
		server := newEndingTurnAPI(t)
		client, _ := passClients(t, server)
		r := &reader{client: client}
		m, err := r.machine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}

		// The pass's final status write gets 409 Conflict too, because
		// the Machine changed, so reconcile's error is expected.
		mm := newMachineMetrics(metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds), &fetcher{})
		_ = reconcile(r, m, "lab", &fetcher{}, mm, &passOutcome{})

		checkNoTurnActions(t, server)
	})
}

func TestAFailedMachineReadCannotAuthorizeAnOldUpdatingTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, readyNode())
		server := &endingTurnAPI{fake: p.server}
		stale, err := kubernetes.GetMachine(p.client, "node-1")
		if err != nil {
			t.Fatal(err)
		}
		// The previous pass read Updating, then wrote UpdatePending.
		// The cluster operator can now reclaim the grant.
		available := stale.Status
		stale.Status.Phase = api.PhaseUpdating
		stale.Metadata.ResourceVersion, err = kubernetes.PublishStatus(p.client, stale, &stale.Status)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := kubernetes.PublishStatus(p.client, stale, &available); err != nil {
			t.Fatal(err)
		}
		unavailable := refusingOnce(server, http.MethodGet, kubernetes.MachinesPath+"/node-1")
		l, _ := testLoop(t, unavailable, &fakeFactsWatch{wake: make(chan struct{}, 1)})
		l.live = nil
		ctx, cancel := context.WithCancel(t.Context())
		go l.run(ctx, stale)
		synctest.Wait()
		cancel()
		synctest.Wait()

		checkNoTurnActions(t, server)
	})
}

func checkNoTurnActions(t *testing.T, server *endingTurnAPI) {
	t.Helper()
	if !server.ended {
		t.Fatal("the pass never reached the turn check")
	}
	changes := slices.DeleteFunc(server.fake.Requests(), func(request string) bool {
		return !slices.Contains([]string{"PATCH /api/v1/nodes/node-1", "DELETE /api/v1/nodes/node-1",
			"POST /api/v1/namespaces/default/pods/web/eviction"}, request)
	})
	if len(changes) != 0 {
		t.Errorf("the pass sent %q after its turn ended, want no cordon, eviction, or Node delete", changes)
	}
	if intent, err := machine.ReadRebootIntent(operatorRunDir); err != nil || intent != nil {
		t.Errorf("the reboot intent is %+v (%v) after the turn ended, want none", intent, err)
	}
}
