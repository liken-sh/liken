package main

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

// rebootTurnsAPI serves a Cluster whose status.rebootTurns has an entry
// for each of the machines.
func rebootTurnsAPI(t *testing.T, machines ...string) *fakeapi.Server {
	t.Helper()
	c := cluster.Cluster{APIVersion: api.APIVersion, Kind: "Cluster", Metadata: api.ObjectMeta{Name: "lab"}}
	for _, name := range machines {
		c.Status.RebootTurns = append(c.Status.RebootTurns, cluster.RebootTurn{Machine: name, MachineResourceVersion: "7"})
	}
	return fakeapi.New(map[string]*fakeapi.Collection{
		kubernetes.ClustersPath: {APIVersion: api.APIVersion, Kind: "Cluster", Items: []map[string]any{toObject(t, c)}},
	})
}

// grantedMachine returns the Machine node-4, with the RebootApproved
// grant of cluster-operator when granted is set.
func grantedMachine(granted bool) *machine.Machine {
	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-4"}}
	if granted {
		m.Status.Conditions = []api.Condition{{Type: machine.RebootApprovedCondition, Status: api.ConditionTrue,
			Reason: "DisruptionBudgetAllows", LastTransitionTime: testNow}}
	}
	return m
}

// A machine has its turn only while it has both an entry in the
// Cluster's status.rebootTurns and the RebootApproved grant. An entry
// with no grant is one that cluster-operator keeps while the machine
// waits for its turn again. A grant with no entry comes from a
// cluster-operator of a release from before status.rebootTurns.
func TestTheMachineHasATurnWithAnEntryAndAGrant(t *testing.T) {
	cases := []struct {
		name    string
		entries []string
		granted bool
		holds   bool
	}{
		{"an entry and a grant", []string{"node-3", "node-4"}, true, true},
		{"an entry with no grant", []string{"node-4"}, false, false},
		{"a grant with no entry", []string{"node-3"}, true, false},
		{"no entries", nil, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &reader{client: testClient(t, rebootTurnsAPI(t, c.entries...))}

			if got := holdsTurn(r, "lab", grantedMachine(c.granted)); got != c.holds {
				t.Errorf("holdsTurn = %v, want %v", got, c.holds)
			}
		})
	}
}

func TestAnUnreadableClusterGrantsNoTurn(t *testing.T) {
	r := &reader{client: testClient(t, fakeapi.New(map[string]*fakeapi.Collection{}))}

	if holdsTurn(r, "lab", grantedMachine(true)) {
		t.Error("holdsTurn = true for a Cluster that the API server does not have, want false")
	}
}

// toObject converts v to the generic form that the fake server
// stores.
func toObject(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshaling the object: %v", err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("unmarshaling the object: %v", err)
	}
	return object
}

// The Cluster watch wakes a pass on an edit of the spec and not on a
// change of status, so its copy can lack a new entry. A machine with
// its grant reads the Cluster from the API server and finds the entry.
func TestAGrantedMachineReadsItsEntryFromTheAPIServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		server := newPassAPI()
		client, watcher := passClients(t, server)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() {}, func(string) {})
		awaitCopies(t, r)
		server.Hold()
		defer server.Release()
		lab, err := kubernetes.GetCluster(client, "lab")
		if err != nil {
			t.Fatalf("reading Cluster lab: %v", err)
		}
		lab.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-1", MachineResourceVersion: "1", Since: testNow}}
		if _, err := kubernetes.PublishClusterStatus(client, lab); err != nil {
			t.Fatalf("adding node-1's entry: %v", err)
		}
		m := grantedMachine(true)
		m.Metadata.Name = "node-1"

		if !holdsTurn(r, "lab", m) {
			t.Error("holdsTurn = false while the watch's copy of the Cluster lacks the new entry, want true from the API server")
		}
	})
}
