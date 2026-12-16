package main

// These tests run the operator's Node access and its status publish
// against a small fake API server.

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// nodeAPI is a fake API server with one Node. It records whether the
// Node was deleted and the path of the last status PUT.
type nodeAPI struct {
	deleted       bool
	publishedPath string
}

func (fake *nodeAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			n := &nodeObject{}
			n.Metadata.Name = "node-1"
			n.Metadata.Labels = map[string]string{"node-role.kubernetes.io/control-plane": "true"}
			_ = json.NewEncoder(w).Encode(n)
		case http.MethodDelete:
			fake.deleted = true
		case http.MethodPut:
			fake.publishedPath = r.URL.Path
		}
	})
}

func TestGetAndDeleteNode(t *testing.T) {
	fake := &nodeAPI{}
	client := testClient(t, fake.handler())
	node, err := (&reader{client: client}).node("node-1")
	if err != nil {
		t.Fatalf("reading the Node: %v", err)
	}
	if _, ok := node.Metadata.Labels["node-role.kubernetes.io/control-plane"]; !ok {
		t.Errorf("the Node labels are %+v, want the control-plane label", node.Metadata.Labels)
	}
	if err := deleteNode(client, "node-1", node.Metadata.UID); err != nil || !fake.deleted {
		t.Errorf("deleting the Node returned %v and the server saw a delete: %v, want no error and a delete", err, fake.deleted)
	}
}

func TestPublishStatusWritesTheStatusSubresource(t *testing.T) {
	fake := &nodeAPI{}
	client := testClient(t, fake.handler())
	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1"}}
	if _, err := kubernetes.PublishStatus(client, m, &machine.MachineStatus{Phase: api.PhaseReady}); err != nil {
		t.Fatalf("publishing the status: %v", err)
	}
	if want := "/apis/liken.sh/v1alpha1/machines/node-1/status"; fake.publishedPath != want {
		t.Errorf("the status was written to %s, want %s", fake.publishedPath, want)
	}
}

// conflictAPI is a fake API server that responds with 409 to the first
// `conflicts` status PUTs, returns a newer copy of the Machine on GET,
// and records the body of the first PUT that succeeds.
type conflictAPI struct {
	conflicts int
	fresh     machine.Machine
	puts      int
	published *machine.Machine
}

func (fake *conflictAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(&fake.fresh)
			return
		}
		fake.puts++
		if fake.puts <= fake.conflicts {
			w.WriteHeader(http.StatusConflict)
			return
		}
		fake.published = &machine.Machine{}
		_ = json.NewDecoder(r.Body).Decode(fake.published)
	})
}

func grantCondition(transition time.Time) api.Condition {
	return api.Condition{
		Type: machine.RebootApprovedCondition, Status: api.ConditionTrue,
		Reason: "TurnGranted", LastTransitionTime: transition,
	}
}

func freshMachine(conditions ...api.Condition) machine.Machine {
	return machine.Machine{
		Metadata: api.ObjectMeta{Name: "node-1", ResourceVersion: "9"},
		Status:   machine.MachineStatus{Conditions: conditions},
	}
}

func TestPublishFullStatusSkipsAnUnchangedStatus(t *testing.T) {
	// A machine with nothing to change reads the same status on every
	// pass, and each identical write would still make the API server
	// and etcd process a request, so the operator does not send it.
	fake := &conflictAPI{}
	client := testClient(t, fake.handler())

	status := &machine.MachineStatus{Phase: api.PhaseReady, Conditions: []api.Condition{
		{Type: "Ready", Status: api.ConditionTrue, Reason: "Reconciled"},
	}}
	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1", ResourceVersion: "7"}}
	m.Status = *status
	if err := publishFullStatus(&reader{client: client}, m, status, inventoryErrors{}); err != nil {
		t.Fatalf("publishing the status: %v", err)
	}
	if fake.puts != 0 {
		t.Errorf("an unchanged status caused %d writes, want none", fake.puts)
	}
}

func TestPublishFullStatusResolvesAConflictWithAFreshRead(t *testing.T) {
	// cluster-operator granted a reboot turn between this pass's read and
	// its write. The retry must send the resourceVersion of the newer
	// copy and keep the grant exactly as cluster-operator wrote it,
	// because cluster-operator decides that a rollout has stalled from
	// the grant's LastTransitionTime.
	granted := grantCondition(testNow)
	fake := &conflictAPI{conflicts: 1, fresh: freshMachine(granted)}
	client := testClient(t, fake.handler())

	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1", ResourceVersion: "7"}}
	status := &machine.MachineStatus{Phase: api.PhaseReady, Conditions: []api.Condition{
		{Type: "Ready", Status: api.ConditionTrue, Reason: "Reconciled"},
	}}
	if err := publishFullStatus(&reader{client: client}, m, status, inventoryErrors{}); err != nil {
		t.Fatalf("publishing the status: %v", err)
	}
	if fake.published.Metadata.ResourceVersion != "9" {
		t.Errorf("the retry sent resourceVersion %s, want 9 from the fresh copy", fake.published.Metadata.ResourceVersion)
	}
	if c := api.FindCondition(fake.published.Status.Conditions, machine.RebootApprovedCondition); c == nil ||
		!c.LastTransitionTime.Equal(testNow) {
		t.Errorf("the RebootApproved condition is %+v, want the fresh copy's grant unchanged", c)
	}
	if c := api.FindCondition(fake.published.Status.Conditions, "Ready"); c == nil || c.Status != api.ConditionTrue {
		t.Errorf("the Ready condition is %+v, want True from this pass", c)
	}
}

func TestAStatusRetryRestoresAMissingConditionWithANewTransitionTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := &conflictAPI{conflicts: 1, fresh: freshMachine()}
		r := &reader{client: testClient(t, fake.handler())}
		m := freshMachine(api.Condition{Type: "Ready", Status: api.ConditionTrue, LastTransitionTime: time.Now()})
		status := m.Status
		status.Phase = api.PhaseReady
		time.Sleep(time.Minute)

		if err := publishFullStatus(r, &m, &status, inventoryErrors{}); err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(fake.published.Status.Conditions, "Ready"); c == nil || !c.LastTransitionTime.Equal(time.Now()) {
			t.Errorf("the restored condition is %+v, want the transition at %v", c, time.Now())
		}
	})
}

func TestPublishFullStatusHonorsAReclaimedGrant(t *testing.T) {
	// cluster-operator reclaimed a grant after this pass read it. The
	// retry must not write the grant again.
	fake := &conflictAPI{conflicts: 1, fresh: freshMachine()}
	client := testClient(t, fake.handler())

	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1", ResourceVersion: "7"}}
	status := &machine.MachineStatus{Conditions: []api.Condition{grantCondition(testNow)}}
	if err := publishFullStatus(&reader{client: client}, m, status, inventoryErrors{}); err != nil {
		t.Fatalf("publishing the status: %v", err)
	}
	if c := api.FindCondition(fake.published.Status.Conditions, machine.RebootApprovedCondition); c != nil {
		t.Errorf("the RebootApproved condition is %+v, want none because cluster-operator reclaimed it", c)
	}
}

func TestAConflictCannotCopyStatusToAReplacementMachine(t *testing.T) {
	m := freshMachine()
	m.Metadata.UID = "original"
	replacement := freshMachine()
	replacement.Metadata.UID = "replacement"
	fake := &conflictAPI{conflicts: 1, fresh: replacement}
	r := &reader{client: testClient(t, fake.handler())}

	err := publishFullStatus(r, &m, &machine.MachineStatus{Phase: api.PhaseReady}, inventoryErrors{})
	if !errors.Is(err, apiclient.ErrConflict) || fake.puts != 1 {
		t.Errorf("the pass sent %d writes and returned %v, want a single conflict", fake.puts, err)
	}
}

func TestPublishFullStatusRetriesOnlyOnce(t *testing.T) {
	// An annotation edit can win a second conflict without waking
	// the loop. The retry timer must still schedule a pass.
	fake := &conflictAPI{conflicts: 2, fresh: freshMachine()}
	client := testClient(t, fake.handler())

	m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1", ResourceVersion: "7"}}
	out := &passOutcome{}
	r := (&reader{client: client}).observedBy(out)
	err := publishFullStatus(r, m, &machine.MachineStatus{Phase: api.PhaseReady}, inventoryErrors{})
	if _, retry := new(retrySchedule).next(out, testNow); !retry {
		t.Error("the second conflict scheduled no retry")
	}
	if !errors.Is(err, apiclient.ErrConflict) {
		t.Errorf("the second conflict returned %v, want apiclient.ErrConflict", err)
	}
	if fake.puts != 2 {
		t.Errorf("the pass sent %d writes, want 2: the first and one retry", fake.puts)
	}
}

func TestAnObservationTimeAloneCannotCauseAStatusWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored *time.Time
	}{
		{"the previous schema dropped the field", nil},
		{"the current schema stored the field", &testNow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := freshMachine()
			m.Status.Hardware.BlockDevicesObservedAt = tc.stored
			observed := testNow.Add(time.Minute)
			status := m.Status
			isolatePass(t)
			var inventory inventoryErrors
			inventory.applyDisks(nil, memoryBacked(), &status.Hardware, nil, nil)
			if inventory.disks != nil {
				t.Fatal(inventory.disks)
			}
			status.Hardware.BlockDevicesObservedAt = &observed
			fake := &conflictAPI{}
			r := &reader{client: testClient(t, fake.handler())}

			if err := publishFullStatus(r, &m, &status, inventoryErrors{}); err != nil {
				t.Fatal(err)
			}
			if fake.puts != 0 {
				t.Errorf("got %d status writes for an observation time alone, want none", fake.puts)
			}

			status.Hardware.BlockDevices = []machine.BlockDevice{{Name: "vda"}}
			if err := publishFullStatus(r, &m, &status, inventoryErrors{}); err != nil {
				t.Fatal(err)
			}
			if fake.published == nil || fake.published.Status.Hardware.BlockDevicesObservedAt == nil || !fake.published.Status.Hardware.BlockDevicesObservedAt.Equal(observed) {
				t.Errorf("the next status write = %+v, want the observation at %v", fake.published, observed)
			}
		})
	}
}
