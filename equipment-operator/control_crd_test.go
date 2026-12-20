package main

import (
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
)

func inMode(base map[string]any, mode string) map[string]any {
	object := runtime.DeepCopyJSON(base)
	if mode != "" {
		object["spec"].(map[string]any)["controlMode"] = mode
	}
	return object
}

func TestControlModeRequiresHold(t *testing.T) {
	for _, schema := range []struct {
		path   string
		object map[string]any
	}{
		{televisionsCRD, televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}})},
		{receiversCRD, receiver(map[string]any{"denon": map[string]any{"address": "amp.example"}, "volume": map[string]any{"max": 60.0}})},
	} {
		validator, structural := celValidator(t, schema.path)
		for _, c := range []struct {
			old, next string
			valid     bool
		}{
			{"", "Direct", false}, {"Legacy", "Hold", true}, {"Hold", "Direct", true}, {"Direct", "Legacy", false}, {"Direct", "", false}, {"Direct", "Hold", true}, {"Hold", "", true},
		} {
			t.Run(schema.path+"/"+c.old+"-to-"+c.next, func(t *testing.T) {
				old, next := inMode(schema.object, c.old), inMode(schema.object, c.next)
				errs, _ := validator.Validate(t.Context(), field.NewPath(""), structural, next, old, celconfig.RuntimeCELCostBudget)
				mustMatch(t, len(errs) == 0, c.valid)
			})
		}
	}
}

func TestIndependentControlsSurvivePruning(t *testing.T) {
	_, schema := celValidator(t, televisionsCRD)
	want := televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}, "controlMode": "Direct"})
	const at = "2026-12-20T12:00:00Z"
	want["status"] = map[string]any{
		"commands":        map[string]any{"show": map[string]any{"id": "a", "at": at, "display": sourceName}},
		"results":         map[string]any{"show": map[string]any{"id": "a", "result": "Sent", "reason": "Confirmed"}},
		"sources":         map[string]any{sourceName: map[string]any{"ready": true, "claim": "media/screen"}, "other": map[string]any{"ready": false}},
		"requests":        map[string]any{sourceName: map[string]any{"id": "b", "at": at, "action": "Wake", "cause": "SetStreamPath"}},
		"controlMode":     "Direct",
		"controlAdapters": map[string]any{"node-1": map[string]any{"mode": "Direct", "generation": int64(1), "pod": "pod", "bus": "bus", "busGeneration": int64(2)}},
	}
	got := runtime.DeepCopyJSON(want)
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, got, want)
	mustSucceed(t, validateObject(t, televisionsCRD, got).ToAggregate())
}
