package main

// Before a pass writes a reboot or restart intent on a granted turn,
// it writes the Machine's status with the resourceVersion that it read.
// cluster-operator ends a turn by removing the grant in a write with
// the resourceVersion that it read. The API server accepts only one of
// two writes from the same version.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

// claimAPI serves the Machine node-1, at generation 3, waiting for its
// turn with its grant, and the Cluster lab with node-1's entry. It
// refuses an update from a stale copy, as the API server does.
func claimAPI(t *testing.T) *fakeapi.Server {
	t.Helper()
	return claimAPIWith(t, api.PhaseUpdatePending,
		api.Condition{Type: "CredentialsConverged", Status: api.ConditionFalse, Reason: "AwaitingTurn", LastTransitionTime: testNow})
}

// claimAPIWith is claimAPI with node-1 in phase, with condition beside
// its grant.
func claimAPIWith(t *testing.T, phase api.Phase, condition api.Condition) *fakeapi.Server {
	t.Helper()
	m := machine.Machine{APIVersion: api.APIVersion, Kind: "Machine", Metadata: api.ObjectMeta{Name: "node-1", Generation: 3}}
	m.Status.Phase = phase
	m.Status.Conditions = []api.Condition{
		condition,
		{Type: machine.RebootApprovedCondition, Status: api.ConditionTrue, Reason: "DisruptionBudgetAllows", LastTransitionTime: testNow},
	}
	lab := cluster.Cluster{APIVersion: api.APIVersion, Kind: "Cluster", Metadata: api.ObjectMeta{Name: "lab"}}
	lab.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-1", MachineResourceVersion: "1", Since: testNow}}
	server := fakeapi.New(map[string]*fakeapi.Collection{
		kubernetes.MachinesPath: {APIVersion: api.APIVersion, Kind: "Machine", Items: []map[string]any{toObject(t, m)}},
		kubernetes.ClustersPath: {APIVersion: api.APIVersion, Kind: "Cluster", Items: []map[string]any{toObject(t, lab)}},
	})
	server.CheckVersions()
	return server
}

// restartOnTurn is the credentials' convergence on a granted turn: it
// asks init to restart k3s.
func restartOnTurn() convergence {
	return convergence{requestRestart: true, hash: "ddd50285b84c",
		condition: notConverged("CredentialsConverged", "RestartRequested", "The k3s restart applies the staged registry credentials")}
}

// endTurn does what cluster-operator does when a turn ends: it removes
// the grant from the copy of the Machine that it read, and removes the
// entry from the Cluster.
func endTurn(t *testing.T, c *apiclient.Client, read machine.Machine) error {
	t.Helper()
	status := read.Status
	status.Conditions = api.RemoveCondition(append([]api.Condition(nil), read.Status.Conditions...), machine.RebootApprovedCondition)
	if _, err := kubernetes.PublishStatus(c, &read, &status); err != nil {
		return err
	}
	lab, err := kubernetes.GetCluster(c, "lab")
	if err != nil {
		t.Fatalf("reading Cluster lab: %v", err)
	}
	lab.Status.RebootTurns = nil
	if _, err := kubernetes.PublishClusterStatus(c, lab); err != nil {
		t.Fatalf("removing node-1's entry: %v", err)
	}
	return nil
}

// cluster-operator ends the turn after the pass read it and before the
// pass writes its intent. The pass's write from the version it read
// gets 409 Conflict, so the pass writes no intent and the machine waits
// for a turn.
func TestATurnEndedDuringThePassWritesNoIntent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &reader{client: testClient(t, claimAPI(t))}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		if !holdsTurn(r, "lab", m) {
			t.Fatal("holdsTurn = false before the turn ended, want true")
		}
		if err := endTurn(t, r.client, *m); err != nil {
			t.Fatalf("ending node-1's turn: %v", err)
		}
		runDir := t.TempDir()
		out := &passOutcome{}

		conv := (&turnClaim{r: r, m: m, out: out}).settle(restartOnTurn(), turnGranted, testNow)
		carryOutConvergence(conv, machine.RegistryCredentialsStore(t.TempDir()), runDir, "registry credentials", testNow, out)

		if intent, err := machine.ReadRestartIntent(runDir); err != nil || intent != nil {
			t.Errorf("the restart intent is %+v (%v) after cluster-operator ended the turn, want none", intent, err)
		}
		if conv.condition.Reason != "AwaitingTurn" {
			t.Errorf("%s is %s, want AwaitingTurn", conv.condition.Type, conv.condition.Reason)
		}
	})
}

func TestAnAnnotationEditDuringATurnClaimStillSchedulesARetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := testClient(t, claimAPI(t))
		m, err := kubernetes.GetMachine(client, "node-1")
		if err != nil {
			t.Fatal(err)
		}
		edited := *m
		edited.Metadata.Annotations = map[string]string{"example.org/note": "ready"}
		body, _ := json.Marshal(edited)
		if err := client.RequestJSON(http.MethodPut, kubernetes.MachinesPath+"/node-1", body, nil); err != nil {
			t.Fatal(err)
		}

		out := &passOutcome{}
		r := (&reader{client: client}).observedBy(out)
		claim := turnClaim{r: r, m: m, out: out}
		conv := claim.settle(restartOnTurn(), turnGranted, testNow)
		if conv.requestRestart || conv.condition.Reason != "AwaitingTurn" {
			t.Fatalf("a stale claim got %+v, want to wait for another pass", conv)
		}
		status := m.Status
		status.Conditions = api.SetCondition(slices.Clone(status.Conditions), conv.condition, testNow)
		if err := publishFullStatus(r, m, &status, inventoryErrors{}); err != nil {
			t.Fatal(err)
		}
		if _, retry := new(retrySchedule).next(out, testNow); !retry {
			t.Error("the final status write cancelled the retry of the refused turn claim")
		}
	})
}

func TestAFinalStatusMatchingTheOriginalStillClearsTheTurnClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, recorder, recorded := recordingClient(t, claimAPI(t))
		r := &reader{client: client, recorder: recorder}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		original := m.Status
		claim := turnClaim{r: r, m: m, out: &passOutcome{}}
		if !claim.hold(restartOnTurn().condition, testNow) {
			t.Fatal("the server refused the turn claim")
		}

		if err := publishFullStatus(r, m, &original, inventoryErrors{}); err != nil {
			t.Fatal(err)
		}
		stored, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(stored.Status.Conditions, "CredentialsConverged"); c == nil || c.Reason != "AwaitingTurn" || stored.Status.Phase != api.PhaseUpdatePending {
			t.Errorf("the Machine is %s with condition %+v, want UpdatePending and AwaitingTurn", stored.Status.Phase, c)
		}
		want := []string{"Normal AwaitingTurn: CredentialsConverged is False"}
		if got := posted(recorded); !slices.Equal(got, want) {
			t.Errorf("the pass posted %q, want %q", got, want)
		}
	})
}

// cluster-operator decides to end the turn from the Machine that it
// read before the pass's write. Its write from that version gets 409
// Conflict, and the Machine shows Updating, so a pass of cluster-operator
// that reads it after the write ends no turn.
func TestATurnClaimedBeforeItEndsKeepsItsGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &reader{client: testClient(t, claimAPI(t))}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		read := *m
		runDir := t.TempDir()

		conv := (&turnClaim{r: r, m: m, out: &passOutcome{}}).settle(restartOnTurn(), turnGranted, testNow)
		ended := endTurn(t, r.client, read)
		carryOutConvergence(conv, machine.RegistryCredentialsStore(t.TempDir()), runDir, "registry credentials", testNow, &passOutcome{})

		if !errors.Is(ended, apiclient.ErrConflict) {
			t.Errorf("cluster-operator's write from the version before the claim returned %v, want 409 Conflict", ended)
		}
		stored, err := kubernetes.GetMachine(r.client, "node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		if stored.Status.Phase != api.PhaseUpdating || api.FindCondition(stored.Status.Conditions, machine.RebootApprovedCondition) == nil {
			t.Errorf("Machine node-1 is %s with conditions %+v, want Updating with its grant", stored.Status.Phase, stored.Status.Conditions)
		}
		if intent, err := machine.ReadRestartIntent(runDir); err != nil || intent == nil {
			t.Errorf("the restart intent is %+v (%v), want one on the claimed turn", intent, err)
		}
	})
}

// A write that fails for another reason, such as an API server that
// does not answer, writes no intent. No event follows a failed write,
// so the pass records a failure, and the loop runs the pass again.
func TestATurnWhoseWriteFailsWritesNoIntentAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &reader{client: testClient(t, fakeapi.New(map[string]*fakeapi.Collection{}))}
		m := grantedMachine(true)
		out := &passOutcome{}

		conv := (&turnClaim{r: r, m: m, out: out}).settle(restartOnTurn(), turnGranted, testNow)

		if conv.requestRestart || conv.condition.Reason != "AwaitingTurn" {
			t.Errorf("conv = %+v, want no restart and the reason AwaitingTurn", conv)
		}
		if len(out.failures) != 1 {
			t.Errorf("the outcome has failures %+v, want the failed write", out.failures)
		}
	})
}

// refusedClaim is the claim of a pass whose write the API server
// refused.
func refusedClaim() *turnClaim {
	return &turnClaim{state: claimRefused, message: machineChangedMessage}
}

// A pass whose claim was refused starts no drain. The gate neither
// cordons the Node nor evicts a pod.
func TestAGateWithARefusedClaimDoesNotDrain(t *testing.T) {
	fake := &drainAPI{pods: []kubernetes.Pod{pod("web", "default")}}
	d := &disruptions{claim: refusedClaim(), out: &passOutcome{}}

	conv := d.gate(&reader{client: testClient(t, fake.handler())}, drainNode(false, false, ""), nil, turnGranted, testNow, rebootingConvergence())

	if conv.requestReboot || conv.condition.Reason != "AwaitingTurn" || fake.patched != "" || len(fake.evictions) != 0 {
		t.Errorf("conv = %+v, patch %q, evictions %v; want no reboot, AwaitingTurn, no cordon, and no eviction",
			conv, fake.patched, fake.evictions)
	}
}

// A machine that another change holds Blocked still reads Updating
// after the write, because an outstanding reboot or restart comes
// before Blocked (phase.go). cluster-operator does not reclaim the
// grant of a machine that is not available.
func TestATurnClaimedOnABlockedMachineReadsUpdating(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &reader{client: testClient(t, claimAPIWith(t, api.PhaseBlocked,
			api.Condition{Type: "SpecConverged", Status: api.ConditionFalse, Reason: "RejectedLastBoot", LastTransitionTime: testNow}))}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}

		(&turnClaim{r: r, m: m, out: &passOutcome{}}).settle(restartOnTurn(), turnGranted, testNow)

		stored, err := kubernetes.GetMachine(r.client, "node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		if stored.Status.Phase != api.PhaseUpdating {
			t.Errorf("Machine node-1 is %s after the write, want Updating", stored.Status.Phase)
		}
	})
}

// The claim names the generation it checked. The request can still
// fail, so only the final status write can report it sent.
func TestATurnClaimRecordsTheGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &reader{client: testClient(t, claimAPI(t))}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}

		(&turnClaim{r: r, m: m, out: &passOutcome{}}).settle(restartOnTurn(), turnGranted, testNow)

		stored, err := kubernetes.GetMachine(r.client, "node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		if c := api.FindCondition(stored.Status.Conditions, "CredentialsConverged"); c == nil || c.Reason != "TurnClaimed" {
			t.Errorf("before publishing intent: %+v, want TurnClaimed", c)
		}
		if c := api.FindCondition(stored.Status.Conditions, "CredentialsConverged"); c == nil || c.ObservedGeneration != 3 {
			t.Errorf("CredentialsConverged is %+v, want observedGeneration 3", c)
		}
	})
}

// A Machine that already reads out of service gets no write. No
// cluster-operator reclaims the grant of such a machine, and only
// machine-operator writes a phase that is available, so the machine
// keeps its turn without the write.
func TestATurnOfAMachineOutOfServiceNeedsNoWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := claimAPIWith(t, api.PhaseUpdating,
			api.Condition{Type: "CredentialsConverged", Status: api.ConditionFalse, Reason: "WaitingForK3s", LastTransitionTime: testNow})
		r := &reader{client: testClient(t, server)}
		m, err := r.freshMachine("node-1")
		if err != nil {
			t.Fatalf("reading Machine node-1: %v", err)
		}
		server.Forget()

		conv := (&turnClaim{r: r, m: m, out: &passOutcome{}}).settle(restartOnTurn(), turnGranted, testNow)

		if !conv.requestRestart || len(server.Requests()) != 0 {
			t.Errorf("requestRestart = %v and requests %q, want the restart and no request", conv.requestRestart, server.Requests())
		}
	})
}
