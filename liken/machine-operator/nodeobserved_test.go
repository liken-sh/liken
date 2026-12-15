package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/kubernetes/watch"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

func prepareReboot(t *testing.T) {
	t.Helper()
	isolatePass(t)
	writeAppliedSysctls(t)
	factsTree = writeFacts(t, &machine.MachineStatus{Role: api.RoleFollower, Boot: machine.BootStatus{
		Time: &claimPassBoot, ManifestSource: machine.ManifestSourceProven,
	}})
}

func rebootPass(t *testing.T, r *reader) (*machine.Machine, *passOutcome) {
	t.Helper()
	current, err := r.machine("node-1")
	if err != nil {
		t.Fatalf("reading Machine node-1: %v", err)
	}
	return rebootPassFrom(t, r, current)
}

func rebootPassFrom(t *testing.T, r *reader, current *machine.Machine) (*machine.Machine, *passOutcome) {
	t.Helper()
	return rebootPassWithFetcher(t, r, current, &fetcher{})
}

func rebootPassWithFetcher(t *testing.T, r *reader, current *machine.Machine, f *fetcher) (*machine.Machine, *passOutcome) {
	t.Helper()
	mm := newMachineMetrics(metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds), f)
	out := &passOutcome{}
	if err := reconcile(r, current, "lab", f, mm, out); err != nil {
		t.Fatalf("reconciling Machine node-1: %v", err)
	}
	written, err := kubernetes.GetMachine(r.client, "node-1")
	if err != nil {
		t.Fatalf("reading Machine node-1 after the pass: %v", err)
	}
	return written, out
}

const webEviction = "POST /api/v1/namespaces/default/pods/web/eviction"

func checkRebootWaits(t *testing.T, fake *fakeapi.Server, m *machine.Machine) {
	t.Helper()
	c := api.FindCondition(m.Status.Conditions, rebootRequestCondition)
	if c == nil || c.Status != api.ConditionFalse || c.Reason != "Draining" || !strings.Contains(c.Message, "Node") {
		t.Errorf("RebootRequestHonored = %+v, want False with reason Draining and the failed Node read", c)
	}
	if !slices.ContainsFunc(m.Status.Pending, func(p machine.PendingDisruption) bool { return p.Condition == rebootRequestCondition }) {
		t.Errorf("pending = %+v, want the reboot request", m.Status.Pending)
	}
	if intent, err := machine.ReadRebootIntent(operatorRunDir); err != nil || intent != nil {
		t.Errorf("reboot intent = %+v (%v), want none while the Node cannot be read", intent, err)
	}
	writes := slices.DeleteFunc(fake.Requests(), func(req string) bool { return strings.HasPrefix(req, "GET ") })
	if want := []string{"PUT " + kubernetes.MachinesPath + "/node-1/status"}; !slices.Equal(writes, want) {
		t.Errorf("writes = %q, want only the final status write %q", writes, want)
	}
}

func TestARequestedRebootWaitsForASuccessfulNodeRead(t *testing.T) {
	for _, c := range []struct {
		status int
		reason string
		retry  bool
	}{
		{http.StatusRequestTimeout, "NodeReadFailed", true},
		{http.StatusInternalServerError, "NodeReadFailed", true},
		{http.StatusNotFound, "NodeNotFound", false},
	} {
		t.Run(http.StatusText(c.status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prepareReboot(t)
				fake := newGrantedTurnAPI(t, readyNode())
				client, recorder, recorded := recordingClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method == http.MethodGet && req.URL.Path == nodesPath+"/node-1" {
						http.Error(w, http.StatusText(c.status), c.status)
						return
					}
					fake.ServeHTTP(w, req)
				}))

				m, out := rebootPass(t, &reader{client: client, recorder: recorder})

				checkRebootWaits(t, fake, m)
				if got := api.FindCondition(m.Status.Conditions, "NodeHealthy"); got == nil || got.ObservedGeneration != 2 || got.Status != api.ConditionTrue || got.Reason != "KubeletReady" {
					t.Errorf("NodeHealthy = %+v, want the KubeletReady result from generation 2", got)
				}
				if _, retry := (&retrySchedule{}).next(out, time.Now()); retry != c.retry {
					t.Errorf("retry = %t with failures %+v, want %t", retry, out.failures, c.retry)
				}
				got := api.FindCondition(m.Status.Conditions, "NodeObserved")
				if got == nil || got.ObservedGeneration != 3 || got.Status != api.ConditionFalse || got.Reason != c.reason {
					t.Fatalf("NodeObserved = %+v, want False with reason %s at generation 3", got, c.reason)
				}
				if events := posted(recorded); !slices.Contains(events, "Normal "+c.reason+": NodeObserved is False: "+got.Message) {
					t.Errorf("Events = %q, want a Normal %s Event about the failed read", events, c.reason)
				}
			})
		})
	}
}

func TestAMissingWatchedNodeWakesTheRebootWhenItReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		fake := newGrantedTurnAPI(t)
		client, watcher := passClients(t, fake)
		wakes := make(chan struct{}, 1)
		r := watchThisMachine(t.Context(), watcher, client, "node-1", "lab", watch.Signal(wakes), func(string) {})
		awaitCopies(t, r)
		fake.Forget()

		m, out := rebootPass(t, r)

		checkRebootWaits(t, fake, m)
		if c := api.FindCondition(m.Status.Conditions, "NodeObserved"); c == nil || c.Reason != "NodeNotFound" {
			t.Errorf("NodeObserved = %+v, want NodeNotFound", c)
		}
		if _, retry := (&retrySchedule{}).next(out, time.Now()); retry || slices.Contains(fake.Requests(), "GET /api/v1/nodes/node-1") {
			t.Errorf("retry = %v, requests = %q, want to wait for the Node watch", retry, fake.Requests())
		}

		woke(wakes)
		body, _ := json.Marshal(readyNode())
		if err := client.RequestJSON(http.MethodPost, nodesPath, body, nil); err != nil {
			t.Fatalf("registering Node node-1: %v", err)
		}
		if !woke(wakes) {
			t.Fatal("the Node registered without waking the operator")
		}
		m, _ = rebootPass(t, r)
		if c := api.FindCondition(m.Status.Conditions, "NodeObserved"); c == nil || c.Status != api.ConditionTrue || c.Reason != "NodeRead" || c.ObservedGeneration != 3 {
			t.Errorf("after registration, NodeObserved = %+v, want True with reason NodeRead at generation 3", c)
		}
		if !slices.Contains(fake.Requests(), webEviction) {
			t.Errorf("requests after registration = %q, want the drain to evict web", fake.Requests())
		}
	})
}

func TestNodeObservationDoesNotChangeAvailability(t *testing.T) {
	conditions := []api.Condition{condition("NodeObserved", "False", "NodeReadFailed")}

	if ready := readyCondition(conditions); ready.Status != api.ConditionTrue || decidePhase(conditions) != api.PhaseReady {
		t.Errorf("Ready = %+v and phase = %s, want True and Ready after a failed Node read alone", ready, decidePhase(conditions))
	}
}

func TestARevokedTurnStopsTheRebootWhenTheNodeReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		server := newEndingTurnAPI(t)
		r := &reader{client: testClient(t, refusingOnce(server, http.MethodGet, nodesPath+"/node-1"))}

		first, _ := rebootPass(t, r)
		second, _ := rebootPass(t, r)

		if c := api.FindCondition(first.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "Draining" {
			t.Errorf("on a failed read, RebootRequestHonored = %+v, want Draining", c)
		}
		if c := api.FindCondition(second.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "AwaitingTurn" {
			t.Errorf("after the turn ended, RebootRequestHonored = %+v, want AwaitingTurn", c)
		}
		if intent, err := machine.ReadRebootIntent(operatorRunDir); err != nil || intent != nil || slices.Contains(server.fake.Requests(), webEviction) {
			t.Errorf("reboot intent = %+v (%v), requests = %q, want no intent or eviction after revocation", intent, err, server.fake.Requests())
		}
	})
}

func expiredDrainNode() map[string]any {
	node := readyNode()
	node["spec"] = map[string]any{"unschedulable": true}
	node["metadata"].(map[string]any)["annotations"] = map[string]any{
		cordonedAnnotation: "true", drainingSinceAnnotation: time.Now().Add(-drainDeadline).Format(time.RFC3339),
	}
	return node
}

func TestAnExpiredDrainWaitsForTheNodeBeforeRebooting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		fake := newGrantedTurnAPI(t, expiredDrainNode())
		r := &reader{client: testClient(t, refusingOnce(fake, http.MethodGet, nodesPath+"/node-1"))}

		first, _ := rebootPass(t, r)
		checkRebootWaits(t, fake, first)
		second, _ := rebootPass(t, r)

		if c := api.FindCondition(second.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "RebootRequested" {
			t.Errorf("after recovery, RebootRequestHonored = %+v, want RebootRequested at the original deadline", c)
		}
		if intent, err := machine.ReadRebootIntent(operatorRunDir); err != nil || intent == nil {
			t.Errorf("after recovery, reboot intent = %+v (%v), want an intent even with the pod still running", intent, err)
		}
		if requests := fake.Requests(); slices.Contains(requests, webEviction) || slices.Contains(requests, "PATCH /api/v1/nodes/node-1") {
			t.Errorf("requests = %q, want no eviction or cordon change after the deadline", requests)
		}
	})
}

// An unrelated wake can start a second pass before the Node watch
// delivers the changes missed during an outage.
func TestARebootCannotUseTheNodeFromBeforeAFailedRead(t *testing.T) {
	for _, c := range []struct {
		code   int
		reason string
		retry  bool
	}{
		{http.StatusNotFound, "NodeNotFound", false},
		{http.StatusInternalServerError, "NodeReadFailed", true},
	} {
		t.Run(http.StatusText(c.code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prepareReboot(t)
				fake := newGrantedTurnAPI(t, expiredDrainNode())
				var reads atomic.Int32
				client, watcher := passClients(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method == http.MethodGet && req.URL.Path == nodesPath+"/node-1" {
						reads.Add(1)
						http.Error(w, http.StatusText(c.code), c.code)
						return
					}
					fake.ServeHTTP(w, req)
				}))
				r := watchThisMachine(t.Context(), watcher, client, "node-1", "lab", func() {}, func(string) {})
				awaitCopies(t, r)
				fake.Hold()
				if err := deleteNode(client, "node-1", "uid-node-1"); err != nil {
					t.Fatalf("deleting the Node: %v", err)
				}
				fake.Forget()
				r.recovered.Store(true)
				first, _ := rebootPass(t, r.throughAPIOnce())
				checkRebootWaits(t, fake, first)

				next, out := rebootPass(t, r.throughAPIOnce())

				if got := api.FindCondition(next.Status.Conditions, "NodeObserved"); got == nil || got.Status != api.ConditionFalse || got.Reason != c.reason {
					t.Errorf("before the watch catches up, NodeObserved = %+v, want False with reason %s", got, c.reason)
				}
				if _, retry := (&retrySchedule{}).next(out, time.Now()); retry != c.retry {
					t.Errorf("retry after the second pass = %t, want %t", retry, c.retry)
				}
				if intent, err := machine.ReadRebootIntent(operatorRunDir); err != nil || intent != nil {
					t.Errorf("before the watch catches up, reboot intent = %+v (%v), want none", intent, err)
				}
				fake.Release()
				synctest.Wait()
				reads.Store(0)
				rebootPass(t, r.throughAPIOnce())
				if retried := reads.Load() != 0; retried != c.retry {
					t.Errorf("after the watch delivered the deletion, retried the GET = %t, want %t", retried, c.retry)
				}
			})
		})
	}
}

func TestAMissingWatchEntryDoesNotHideNodeRecoveryAfterAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		fake := newGrantedTurnAPI(t)
		client, watcher := passClients(t, refusingOnce(fake, http.MethodGet, nodesPath+"/node-1"))
		r := watchThisMachine(t.Context(), watcher, client, "node-1", "lab", func() {}, func(string) {})
		awaitCopies(t, r)
		fake.Hold()
		body, _ := json.Marshal(readyNode())
		if err := client.RequestJSON(http.MethodPost, nodesPath, body, nil); err != nil {
			t.Fatalf("registering Node node-1: %v", err)
		}
		r.recovered.Store(true)

		first, _ := rebootPass(t, r.throughAPIOnce())
		if c := api.FindCondition(first.Status.Conditions, "NodeObserved"); c == nil || c.Reason != "NodeReadFailed" {
			t.Fatalf("on recovery, NodeObserved = %+v, want NodeReadFailed", c)
		}
		next, _ := rebootPass(t, r.throughAPIOnce())
		if c := api.FindCondition(next.Status.Conditions, "NodeObserved"); c == nil || c.Reason != "NodeRead" {
			t.Errorf("on retry, NodeObserved = %+v, want NodeRead even before the registration reaches the watch", c)
		}

		fake.Release()
		synctest.Wait()
		fake.Forget()
		if _, err := r.node("node-1"); err != nil || len(fake.Requests()) != 0 {
			t.Errorf("after the watch caught up, read error = %v, requests = %q, want the Node from the watch", err, fake.Requests())
		}
	})
}
