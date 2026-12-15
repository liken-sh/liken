package cluster

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func fluxClusterSchema(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("manifests/clusters-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var crd map[string]any
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	version := crd["spec"].(map[string]any)["versions"].([]any)[0].(map[string]any)
	return version["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)
}

func TestFluxTransferLeavesVersionAvailableForRollback(t *testing.T) {
	root := fluxClusterSchema(t)
	rules := root["x-kubernetes-validations"].([]any)
	for _, validation := range rules {
		rule := validation.(map[string]any)["rule"].(string)
		if strings.Contains(rule, "fluxSyncTransfer") && strings.Contains(rule, ".spec.version") {
			t.Error("the transfer admission rule can strand a fleet on the activation release")
		}
	}
}

func TestTheClusterSchemaKeepsTheFluxSyncTransfer(t *testing.T) {
	fields := fluxClusterSchema(t)["properties"].(map[string]any)
	const id = "00112233-4455-6677-8899-aabbccddeeff"
	for _, tc := range []struct {
		section string
		value   any
	}{
		{"spec", ClusterSpec{FluxSyncTransfer: &FluxSyncTransfer{ID: id, Machines: map[string]string{"node-1": "uid"}, SourceUID: "source", SyncUID: "sync"}}},
		{"status", ClusterStatus{FluxSyncTransfer: FluxSyncTransferStatus{ApprovedID: id, ActiveID: id, AdoptedID: id, Protocol: "1", PodUID: "pod"}}},
	} {
		t.Run(tc.section, func(t *testing.T) {
			raw, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Transfer map[string]any `json:"fluxSyncTransfer"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			schema, _ := fields[tc.section].(map[string]any)["properties"].(map[string]any)["fluxSyncTransfer"].(map[string]any)
			declared, _ := schema["properties"].(map[string]any)
			if got, want := slices.Sorted(maps.Keys(declared)), slices.Sorted(maps.Keys(body.Transfer)); len(got) == 0 || !slices.Equal(got, want) {
				t.Errorf("%s.fluxSyncTransfer declares %q, want %q", tc.section, got, want)
			}
		})
	}
}
