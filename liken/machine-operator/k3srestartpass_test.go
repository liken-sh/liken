package main

// The credentials steps of a pass while init waits for the k3s that it
// restarted to send READY=1. init writes the facts of a restart only
// after READY=1, so until then the facts name the credentials of the
// previous run, and the staged copy is still staged.

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

const waitingCredentialsConfig = `{"auths":{"mirror.example:5000":{"username":"puller","password":"hunter2"}}}`

// credentialsRestartAPI serves the registry-credentials Secret, the
// Disruptions collection, and the Machine node-1 that a pass writes
// before its restart intent.
func credentialsRestartAPI() *fakeapi.Server {
	return fakeapi.New(map[string]*fakeapi.Collection{
		kubernetes.MachinesPath: {APIVersion: api.APIVersion, Kind: "Machine", Items: []map[string]any{
			fakeapi.Object(api.APIVersion, "Machine", "", "node-1", nil),
		}},
		"/api/v1/namespaces/liken-system/secrets": {APIVersion: "v1", Kind: "Secret", Items: []map[string]any{
			fakeapi.Object("v1", "Secret", "liken-system", "registry-credentials", map[string]any{
				"type": "kubernetes.io/dockerconfigjson",
				"data": map[string]any{".dockerconfigjson": base64.StdEncoding.EncodeToString([]byte(waitingCredentialsConfig))},
			}),
		}},
		kubernetes.DisruptionsPath: {APIVersion: api.APIVersion, Kind: "Disruption"},
	})
}

// runCredentialsPass runs the credentials steps of a pass with a
// granted turn, in the order that reconcile runs them, and returns the
// conditions it would publish and the pass's outcome.
func runCredentialsPass(t *testing.T, r *reader, store machine.ManifestStore, runDir string, facts *machine.MachineStatus) ([]api.Condition, *passOutcome) {
	t.Helper()
	out := &passOutcome{}
	m := machineWithPolicy(machine.RebootAuto)
	requests, err := r.requests(m.Metadata.Name)
	if err != nil {
		t.Fatalf("reading the Disruptions of node-1: %v", err)
	}
	disr := &disruptions{out: out}
	claim := &turnClaim{r: r, m: m, read: m.Status, out: out}
	conv := claim.settle(disr.gate(r, nil, nil, turnGranted, testNow,
		convergeRegistryCredentials(r, store, withRequestApprovals(m, requests), facts, turnGranted)), turnGranted, testNow)
	credentials := carryOutConvergence(conv, store, runDir, "registry credentials", testNow, out)
	var pending []machine.PendingDisruption
	if conv.pending != nil {
		pending = append(pending, *conv.pending)
	}
	syncOwnRequest(r, m, requests, ownRequest(m.Metadata.Name, pending, noDemotion))

	return []api.Condition{credentials, readK3sRestartCondition(factsTree)}, out
}

// Two passes while the new k3s has not sent READY=1 keep the restart
// Disruption, so cluster-operator does not end the turn. Each pass
// writes a restart intent, because its turn is granted and the facts
// still show drift, and init ignores that intent. No pass stages the
// credentials again, because the operator finds its own bytes staged.
func TestAPassWhileTheRestartedK3sIsNotReadyKeepsItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		r := &reader{client: testClient(t, credentialsRestartAPI())}
		root, runDir := t.TempDir(), t.TempDir()
		store := machine.RegistryCredentialsStore(root)

		desired, err := desiredRegistryCredentials(dockerConfigSecret(waitingCredentialsConfig))
		if err != nil {
			t.Fatalf("reading the desired credentials: %v", err)
		}
		staged, _, err := machine.RenderRegistryCredentials(desired)
		if err != nil {
			t.Fatalf("rendering the staged credentials: %v", err)
		}
		if err := store.WriteStaged(staged); err != nil {
			t.Fatalf("staging the credentials: %v", err)
		}
		stagedPath := filepath.Join(root, "registries", "staged.yaml")
		before, err := os.Stat(stagedPath)
		if err != nil {
			t.Fatalf("reading the staged credentials file: %v", err)
		}
		if err := factsTree.WriteK3sRestart(machine.K3sRestart{State: machine.K3sRestartWaiting}); err != nil {
			t.Fatalf("writing the restart fact: %v", err)
		}
		facts := credentialFacts("the-hash-of-the-previous-run")

		for pass := range 2 {
			conditions, out := runCredentialsPass(t, r, store, runDir, facts)

			if phase := decidePhase(conditions); phase != api.PhaseUpdating {
				t.Errorf("after pass %d the phase is %s, want Updating so the machine keeps its turn", pass+1, phase)
			}
			restart := conditions[1]
			if restart.Status != api.ConditionFalse || restart.Reason != "WaitingForK3s" {
				t.Errorf("after pass %d %s is %s %s, want False WaitingForK3s", pass+1, restart.Type, restart.Status, restart.Reason)
			}
			if len(out.failures) != 0 {
				t.Errorf("after pass %d the outcome has failures %+v, want none", pass+1, out.failures)
			}
		}

		requests, err := r.requests("node-1")
		if err != nil {
			t.Fatalf("reading the Disruptions of node-1: %v", err)
		}
		if len(requests) != 1 || requests[0].Metadata.Name != "node-1.machine-operator" || requests[0].Spec.Kind != disruption.KindRestart {
			t.Errorf("after two passes the Disruptions are %+v, want the one restart request of node-1", requests)
		}
		if intent, err := machine.ReadRestartIntent(runDir); err != nil || intent == nil {
			t.Errorf("the restart intent is %+v (%v), want one, because the turn is granted and drift remains", intent, err)
		}
		after, err := os.Stat(stagedPath)
		if err != nil {
			t.Fatalf("reading the staged credentials file: %v", err)
		}
		if raw, _ := store.LoadStaged(); string(raw) != string(staged) || !os.SameFile(before, after) {
			t.Error("the staged credentials file was written again, want the operator's own bytes left as they were")
		}
	})
}
