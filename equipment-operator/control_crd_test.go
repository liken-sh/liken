package main

import (
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestTheSchemasPruneRetiredFields(t *testing.T) {
	for _, c := range []struct {
		path   string
		object map[string]any
	}{
		{televisionsCRD, televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}})},
		{receiversCRD, receiver(map[string]any{"denon": map[string]any{"address": "amp.example"}, "volume": map[string]any{"max": 60.0}})},
	} {
		t.Run(c.path, func(t *testing.T) {
			_, schema := celValidator(t, c.path)
			c.object["status"] = map[string]any{}
			got := runtime.DeepCopyJSON(c.object)
			spec := got["spec"].(map[string]any)
			spec["controlMode"] = "Direct"
			spec["session"] = map[string]any{}
			got["status"] = map[string]any{"controlMode": "Direct", "controlAdapters": map[string]any{}, "session": map[string]any{}, "screenAsk": map[string]any{}, "powerRead": map[string]any{}, "wokeAt": "time", "standbyAt": "time"}
			pruning.Prune(got, schema, true)
			mustDeepEqual(t, got, c.object)
		})
	}
}

func TestTheReceiverKeepsTheCeilingAndDropsKeyPressSettings(t *testing.T) {
	_, schema := celValidator(t, receiversCRD)
	volume := map[string]any{"max": 60.0, "step": 0.5, "indicator": "Receiver"}
	got := receiver(map[string]any{"denon": map[string]any{"address": "amp.example"}, "volume": volume})
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, volume, map[string]any{"max": 60.0})
}

func TestIndependentControlsSurvivePruning(t *testing.T) {
	_, schema := celValidator(t, televisionsCRD)
	want := televisionObject(map[string]any{"cec": map[string]any{"bus": "den"}})
	const at = "2026-12-20T12:00:00Z"
	want["status"] = map[string]any{
		"commands": map[string]any{"show": map[string]any{"id": "a", "at": at, "display": sourceName}},
		"results":  map[string]any{"show": map[string]any{"id": "a", "result": "Sent", "reason": "Confirmed"}},
		"sources":  map[string]any{sourceName: map[string]any{"ready": true, "claim": "media/screen"}, "other": map[string]any{"ready": false}},
		"requests": map[string]any{sourceName: map[string]any{"id": "b", "at": at, "action": "Wake", "cause": "SetStreamPath"}},
	}
	got := runtime.DeepCopyJSON(want)
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, got, want)
	mustSucceed(t, validateObject(t, televisionsCRD, got).ToAggregate())
}
