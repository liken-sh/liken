package main

// These tests run Bridges through the CRD's own schema, as crd_test.go
// does for Brokers. Each value of a topic is written into Mosquitto's
// configuration, so the schema refuses each value that would break the
// line or the file.

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
)

const bridgeCRD = "deploy/bridges-crd.yaml"

// bridgeObject is a Bridge as kubectl sends it, with the topics given.
func bridgeObject(topics ...any) map[string]any {
	return map[string]any{
		"apiVersion": brokerAPIVersion, "kind": bridgeKind,
		"metadata": map[string]any{"name": "home-assistant", "namespace": "media"},
		"spec": map[string]any{
			"local":  map[string]any{"brokerName": "bus"},
			"remote": map[string]any{"brokerName": "house"},
			"topics": topics,
		},
	}
}

func TestTheCRDAcceptsOnlyBridgesTheOperatorCanWrite(t *testing.T) {
	topic := func(fields ...any) map[string]any {
		out := map[string]any{"pattern": "players/+/+/status"}
		for i := 0; i < len(fields); i += 2 {
			out[fields[i].(string)] = fields[i+1]
		}
		return out
	}
	cases := []struct {
		name    string
		object  map[string]any
		wantErr bool
	}{
		{"a topic with every field", bridgeObject(topic("direction", "Both", "qos", 2, "localPrefix", "liken/media/", "remotePrefix", "house/")), false},
		{"a pattern of #", bridgeObject(topic("pattern", "#")), false},
		{"a pattern that ends in /#", bridgeObject(topic("pattern", "players/#")), false},
		{"a pattern of + levels", bridgeObject(topic("pattern", "+/a/+")), false},
		{"no topics", bridgeObject(), true},
		{"an empty pattern", bridgeObject(topic("pattern", "")), true},
		{"a pattern with a space", bridgeObject(topic("pattern", "players /status")), true},
		{"a pattern with a newline", bridgeObject(topic("pattern", "players\nconnection other")), true},
		{"a pattern with a quote", bridgeObject(topic("pattern", `players"`)), true},
		{"a # that is not the last level", bridgeObject(topic("pattern", "#/status")), true},
		{"a # inside a level", bridgeObject(topic("pattern", "players#")), true},
		{"a + inside a level", bridgeObject(topic("pattern", "players+/status")), true},
		{"a + in a prefix", bridgeObject(topic("localPrefix", "liken/+/")), true},
		{"a # in a prefix", bridgeObject(topic("remotePrefix", "#")), true},
		{"a space in a prefix", bridgeObject(topic("remotePrefix", "house media/")), true},
		{"out of $SYS", bridgeObject(topic("pattern", "$SYS/broker/#", "remotePrefix", "house/")), false},
		{"in to $SYS", bridgeObject(topic("pattern", "$SYS/broker/bridges/+/state", "direction", "In")), true},
		{"both ways under a prefix of $SYS", bridgeObject(topic("pattern", "#", "direction", "Both", "localPrefix", "$SYS/")), true},
		{"a quote in a prefix", bridgeObject(topic("localPrefix", `""`)), true},
		{"a direction of out", bridgeObject(topic("direction", "out")), true},
		{"a QoS of 3", bridgeObject(topic("qos", 3)), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := admitTo(t, bridgeCRD, c.object)
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("the API server returned the errors %v, want errors: %v", errs, c.wantErr)
			}
		})
	}
}

func TestTheCRDRequiresBothEndsOfABridge(t *testing.T) {
	object := bridgeObject(map[string]any{"pattern": "#"})
	delete(object["spec"].(map[string]any), "remote")
	if _, errs := admitTo(t, bridgeCRD, object); len(errs) == 0 {
		t.Errorf("the API server accepts a Bridge with no remote end")
	}
}

func TestATopicIsCopiedOutAtQoS0WithNoPrefixesByDefault(t *testing.T) {
	stored, errs := admitTo(t, bridgeCRD, bridgeObject(map[string]any{"pattern": "players/#"}))
	if len(errs) > 0 {
		t.Fatalf("the API server refuses the Bridge: %v", errs)
	}
	got := stored["spec"].(map[string]any)["topics"].([]any)[0].(map[string]any)
	want := map[string]any{"pattern": "players/#", "direction": "Out", "qos": int64(0), "localPrefix": "", "remotePrefix": ""}
	body, _ := json.Marshal(got)
	wantBody, _ := json.Marshal(want)
	if string(body) != string(wantBody) {
		t.Errorf("the stored topic is %s, want %s", body, wantBody)
	}
}

func TestTheSchemaKeepsTheBridgeStatusTheOperatorWrites(t *testing.T) {
	b := bridge{
		Spec: bridgeSpec{Local: bridgeLocal{BrokerName: "bus"}, Remote: bridgeRemote{BrokerName: "house", Namespace: "home"},
			Topics: []bridgeTopic{{Pattern: "#", Direction: directionOut}}},
		Status: bridgeStatus{ObservedGeneration: 3, ClientID: "media.home-assistant.0a1b2c3d", Conditions: []condition{
			{Type: conditionConnected, Status: "True", ObservedGeneration: 3, Reason: reasonConnected, Message: "Connected",
				LastTransitionTime: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)},
		}},
	}
	b.APIVersion, b.Kind, b.Name, b.Namespace = brokerAPIVersion, bridgeKind, "home-assistant", "media"
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("encoding the Bridge: %v", err)
	}
	var written map[string]any
	if err := json.Unmarshal(body, &written); err != nil {
		t.Fatalf("decoding the Bridge: %v", err)
	}
	if pruned := pruning.PruneWithOptions(written, structuralSchema(t, bridgeCRD), true,
		structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}); len(pruned) > 0 {
		t.Errorf("the API server prunes %v from the Bridge that the operator writes", pruned)
	}
	if _, errs := admitTo(t, bridgeCRD, written); len(errs) > 0 {
		t.Errorf("the API server refuses the Bridge that the operator writes: %v", errs)
	}
}

func TestTheBridgeCRDPrinterColumns(t *testing.T) {
	var got []string
	for _, column := range loadCRD(t, bridgeCRD).Spec.Versions[0].AdditionalPrinterColumns {
		got = append(got, column.Name+" "+column.JSONPath)
	}
	want := []string{
		"Local .spec.local.brokerName",
		"Remote .spec.remote.brokerName",
		`Connected .status.conditions[?(@.type=="Connected")].status`,
		"Age .metadata.creationTimestamp",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the printer columns are %q, want %q", got, want)
	}
}
