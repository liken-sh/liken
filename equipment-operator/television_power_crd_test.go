package main

import (
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestTelevisionPowerCommandAndResultSurvivePruning(t *testing.T) {
	t.Parallel()
	_, schema := celValidator(t, televisionsCRD)
	want := televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}})
	want["status"] = map[string]any{
		"commands": map[string]any{"power": map[string]any{"id": "a", "at": "2026-12-20T12:00:00Z", "power": "Read"}},
		"results":  map[string]any{"power": map[string]any{"id": "a", "result": "Sent", "reason": "Confirmed", "power": "ToOn"}},
	}
	got := runtime.DeepCopyJSON(want)
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, got, want)
	mustSucceed(t, validateObject(t, televisionsCRD, got).ToAggregate())
}

func TestTelevisionPowerSchema(t *testing.T) {
	t.Parallel()
	_, schema := celValidator(t, televisionsCRD)
	const at = "2026-12-20T12:00:00.123Z"
	cases := []struct {
		name    string
		field   string
		power   map[string]any
		wantErr bool
	}{
		{"wake", "commands", map[string]any{"id": "a", "at": at, "power": "On"}, false},
		{"standby", "commands", map[string]any{"id": "a", "at": at, "power": "Standby"}, false},
		{"wake with display", "commands", map[string]any{"id": "a", "at": at, "power": "On", "display": "hdmi-a-1"}, false},
		{"missing power", "commands", map[string]any{"id": "a", "at": at}, true},
		{"unknown power", "commands", map[string]any{"id": "a", "at": at, "power": "Off"}, true},
		{"missing id", "commands", map[string]any{"at": at, "power": "Read"}, true},
		{"empty id", "commands", map[string]any{"id": "", "at": at, "power": "Read"}, true},
		{"missing time", "commands", map[string]any{"id": "a", "power": "Read"}, true},
		{"invalid time", "commands", map[string]any{"id": "a", "at": "later", "power": "Read"}, true},
		{"started", "results", map[string]any{"id": "a", "result": "Started"}, false},
		{"already on", "results", map[string]any{"id": "a", "result": "Unchanged", "power": "On"}, false},
		{"confirmed standby", "results", map[string]any{"id": "a", "result": "Sent", "power": "Standby"}, false},
		{"unconfirmed standby", "results", map[string]any{"id": "a", "result": "Failed", "power": "ToStandby"}, false},
		{"no reply", "results", map[string]any{"id": "a", "result": "Failed", "reason": "NoReply"}, false},
		{"rejected", "results", map[string]any{"id": "a", "result": "Rejected"}, false},
		{"missing result id", "results", map[string]any{"result": "Started"}, true},
		{"missing result", "results", map[string]any{"id": "a"}, true},
		{"unknown result", "results", map[string]any{"id": "a", "result": "Done"}, true},
		{"invalid reading", "results", map[string]any{"id": "a", "result": "Sent", "power": "Read"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tv := televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}})
			tv["status"] = map[string]any{c.field: map[string]any{"power": c.power}}
			pruning.Prune(tv, schema, true)
			errs := validateObject(t, televisionsCRD, tv)
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation errors are %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}
