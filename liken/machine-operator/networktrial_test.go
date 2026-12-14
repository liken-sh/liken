package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

const previousDocument = "kind: Machine\nmetadata: {name: node-1}\nspec: {network: {interfaces: [{name: eth0}]}}\n"
const trialDocument = "kind: Machine\nmetadata: {name: node-1}\nspec: {network: {interfaces: [{name: eth1}]}}\n"

func stagedMachinePass(t *testing.T, previous string) machine.ManifestStore {
	t.Helper()
	prepareReboot(t)
	saved := machineFiles
	t.Cleanup(func() { machineFiles = saved })
	store := machine.MachineManifests(t.TempDir())
	machineFiles.store = store
	machineFiles.manifest = filepath.Join(t.TempDir(), "machine.yaml")
	machineFiles.bootID = filepath.Join(t.TempDir(), "boot_id")
	raw := []byte(trialDocument)
	hash := machine.ManifestHash(raw)
	if err := os.WriteFile(machineFiles.manifest, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(machineFiles.bootID, []byte("current\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteProven([]byte(previous)); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteStaged(raw); err != nil {
		t.Fatal(err)
	}
	if err := factsTree.WriteBootManifest(machine.ManifestSourceStaged, hash); err != nil {
		t.Fatal(err)
	}
	return store
}

func networkTrialPass(t *testing.T) machine.ManifestStore {
	t.Helper()
	store := stagedMachinePass(t, previousDocument)
	if err := store.BeginNetworkTrial([]byte(trialDocument)); err != nil {
		t.Fatal(err)
	}
	return store
}

func trialNode(bootID string) map[string]any {
	node := readyNode()
	node["status"].(map[string]any)["nodeInfo"] = map[string]any{"bootID": bootID}
	return node
}

func TestMachinePromotionReadsTheNodeEvenWithAWarmCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := networkTrialPass(t)
		fake := newPassAPIWithNode(trialNode("current"))
		client, watcher := passClients(t, fake)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() {}, func(string) {})
		awaitCopies(t, r)
		fake.Forget()
		m, _ := rebootPass(t, r)
		if !slices.Contains(fake.Requests(), "GET /api/v1/nodes/node-1") {
			t.Errorf("requests %v, want a fresh Node read", fake.Requests())
		}
		if raw, err := store.LoadProven(); err != nil || string(raw) != trialDocument {
			t.Errorf("proven %q with error %v, want the running manifest", raw, err)
		}
		if m.Status.Boot.ManifestSource != machine.ManifestSourceProven {
			t.Errorf("boot source %q, want Proven", m.Status.Boot.ManifestSource)
		}
		awaitEcho(t, fake, r)
		fake.Forget()
		m, _ = rebootPass(t, r)
		if m.Status.Boot.ManifestSource != machine.ManifestSourceProven || slices.Contains(fake.Requests(), "GET /api/v1/nodes/node-1") {
			t.Errorf("boot source %q, requests %v, want Proven without a second GET", m.Status.Boot.ManifestSource, fake.Requests())
		}
	})
}

func checkTrialWaiting(t *testing.T, store machine.ManifestStore, r *reader) {
	t.Helper()
	m, out := rebootPass(t, r)
	if raw, err := store.LoadProven(); err != nil || string(raw) != previousDocument {
		t.Errorf("proven %q with error %v, want previous", raw, err)
	}
	if raw, err := store.LoadStaged(); err != nil || raw != nil {
		t.Errorf("staged %q with error %v, want no edit visible to an older slot", raw, err)
	}
	if got, err := store.LoadRejection(); err != nil || got == nil || got.Hash != machine.ManifestHash([]byte(trialDocument)) {
		t.Errorf("rejection %v with error %v, want the fallback protected", got, err)
	}
	if c := api.FindCondition(m.Status.Conditions, "SpecConverged"); c == nil || c.Status != api.ConditionFalse || c.Reason != "Proving" {
		t.Errorf("SpecConverged %v, want Proving", c)
	}
	if m.Status.Boot.Rejection != nil {
		t.Errorf("the running trial reports a rejection: %v", m.Status.Boot.Rejection)
	}
	if out.failureCount() == 0 {
		t.Error("no retry scheduled while waiting for proof")
	}
}

func TestAMachineNetworkTrialWaitsForProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		bootID string
		change func(machine.ManifestStore) error
	}{
		{"earlier boot", "previous", func(machine.ManifestStore) error { return nil }},
		{"missing boot ID", "", func(machine.ManifestStore) error { return nil }},
		{"different manifest", "current", func(machine.ManifestStore) error {
			return os.WriteFile(machineFiles.manifest, []byte("other"), 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := networkTrialPass(t)
				if err := tc.change(store); err != nil {
					t.Fatal(err)
				}
				client := testClient(t, newPassAPIWithNode(trialNode(tc.bootID)))
				checkTrialWaiting(t, store, &reader{client: client})
			})
		})
	}
}

func TestAnAPIOutageCannotProveANetworkTrialFromCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := networkTrialPass(t)
		fake := newPassAPIWithNode(trialNode("current"))
		client, watcher := passClients(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == "GET" && req.URL.Path == nodesPath+"/node-1" {
				http.Error(w, "offline", http.StatusServiceUnavailable)
				return
			}
			fake.ServeHTTP(w, req)
		}))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() {}, func(string) {})
		awaitCopies(t, r)
		checkTrialWaiting(t, store, r)
	})
}

func TestAnExpiredMachineTrialCannotClearItsRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := networkTrialPass(t)
		if won, err := store.ResolveNetworkTrial(machine.ManifestHash([]byte(trialDocument)), "expired"); err != nil || !won {
			t.Fatalf("expiring the trial returned %t and %v, want true and no error", won, err)
		}
		client := testClient(t, newPassAPIWithNode(trialNode("current")))
		m, _ := rebootPass(t, &reader{client: client})
		if c := api.FindCondition(m.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "RejectedLastBoot" {
			t.Errorf("SpecConverged %v, want RejectedLastBoot", c)
		}
		if got, err := store.LoadRejection(); err != nil || got == nil || got.Reason != "expired" {
			t.Errorf("rejection %v with error %v, want expired", got, err)
		}
	})
}

func TestAStagedNetworkEditWithTheWrongMarkerStaysUnproven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := stagedMachinePass(t, previousDocument)
		if err := store.WriteAttempted("other"); err != nil {
			t.Fatal(err)
		}
		client := testClient(t, newPassAPIWithNode(trialNode("current")))
		m, _ := rebootPass(t, &reader{client: client})
		if c := api.FindCondition(m.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "Proving" {
			t.Errorf("SpecConverged %v, want Proving", c)
		}
		if raw, err := store.LoadStaged(); err != nil || string(raw) != trialDocument {
			t.Errorf("staged %q with error %v, want the trial unchanged", raw, err)
		}
	})
}

func TestAnUnchangedNetworkNeedsNoProofAfterAFailedPromotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := stagedMachinePass(t, "kind: Machine\nmetadata: {name: node-1}\nspec: {network: {interfaces: [{name: eth1}]}, rlimits: {nofile: \"1048576\"}}\n")
		r := &reader{client: testClient(t, newPassAPI())}
		trial, _, err := machine.ParseKnown([]byte(trialDocument))
		if err != nil {
			t.Fatal(err)
		}
		if err = factsTree.WriteBootNetwork(&trial.Spec.Network); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, r, func(s *machine.MachineSpec) { s.Network = trial.Spec.Network })
		m, _ := rebootPass(t, r)
		if c := api.FindCondition(m.Status.Conditions, "SpecConverged"); c == nil || c.Status != api.ConditionTrue {
			t.Errorf("SpecConverged %v, want True", c)
		}
		if raw, err := store.LoadProven(); err != nil || string(raw) != trialDocument {
			t.Errorf("proven %q with error %v, want the running manifest without the previous limit", raw, err)
		}
		if raw, err := store.LoadStaged(); err != nil || raw != nil {
			t.Errorf("staged %q with error %v, want cleanup", raw, err)
		}
	})
}

func TestOrdinaryBootPromotionWaitsWhenTheStageChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		previous := trialDocument + "# previous version\n"
		store := stagedMachinePass(t, previous)
		replacement := []byte(trialDocument + "# next edit\n")
		if err := store.WriteStaged(replacement); err != nil {
			t.Fatal(err)
		}
		r := &reader{client: testClient(t, newPassAPI())}

		m, out := rebootPass(t, r)

		if c := api.FindCondition(m.Status.Conditions, "SpecConverged"); c == nil || c.Reason != "Proving" || out.failureCount() == 0 {
			t.Errorf("after the stage changed, got %+v and %d failures, want a retry", c, out.failureCount())
		}
		if raw, err := store.LoadStaged(); err != nil || string(raw) != string(replacement) {
			t.Errorf("stage after a failed promotion was %q, %v, want the next edit", raw, err)
		}
		if raw, err := store.LoadProven(); err != nil || string(raw) != previous {
			t.Errorf("proof after a failed promotion was %q, %v, want the previous version", raw, err)
		}
	})
}
