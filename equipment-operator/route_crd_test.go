package main

import (
	"strings"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestRouteAndCapabilitiesSurvivePruning(t *testing.T) {
	t.Parallel()
	_, schema := celValidator(t, receiversCRD)
	want := receiver(map[string]any{"wiim": map[string]any{"uuid": "000011112222333344445555"}})
	const at = "2026-12-20T12:00:00Z"
	want["status"] = map[string]any{
		"commands": map[string]any{
			"route":  map[string]any{"id": "input", "at": at, "power": "On", "input": "optical"},
			"volume": map[string]any{"id": "volume", "at": at, "mute": false},
		},
		"results": map[string]any{
			"route":  map[string]any{"id": "input", "result": "Sent", "reason": "CommandSent"},
			"volume": map[string]any{"id": "volume", "result": "Started"},
		},
		"capabilities": map[string]any{
			"standby":    false,
			"inputs":     []any{"optical", "hdmi"},
			"soundModes": []any{},
			"volume":     map[string]any{"min": 0.0, "max": 100.0, "step": 1.0},
		},
	}
	got := runtime.DeepCopyJSON(want)
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, got, want)
	if errs := validateReceiver(t, got); len(errs) > 0 {
		t.Fatalf("valid route and volume: %v", errs)
	}
}

func TestRouteCommandSchema(t *testing.T) {
	t.Parallel()
	const at = "2026-12-20T12:00:00.123Z"
	cases := []struct {
		name    string
		command map[string]any
		wantErr bool
	}{
		{"wake and select", map[string]any{"id": "a", "at": at, "power": "On", "input": "CBL/SAT", "soundMode": "DOLBY DIGITAL"}, false},
		{"input", map[string]any{"id": "a", "at": at, "input": "line-in"}, false},
		{"mode", map[string]any{"id": "a", "at": at, "soundMode": "STEREO"}, false},
		{"standby", map[string]any{"id": "a", "at": at, "power": "Standby"}, false},
		{"standby with input", map[string]any{"id": "a", "at": at, "power": "Standby", "input": "GAME"}, true},
		{"standby with mode", map[string]any{"id": "a", "at": at, "power": "Standby", "soundMode": "DIRECT"}, true},
		{"unsupported power", map[string]any{"id": "a", "at": at, "power": "Off"}, true},
		{"no target", map[string]any{"id": "a", "at": at}, true},
		{"missing id", map[string]any{"at": at, "input": "GAME"}, true},
		{"empty id", map[string]any{"id": "", "at": at, "power": "On"}, true},
		{"missing time", map[string]any{"id": "a", "input": "GAME"}, true},
		{"invalid time", map[string]any{"id": "a", "at": "later", "input": "GAME"}, true},
		{"empty input", map[string]any{"id": "a", "at": at, "input": ""}, true},
		{"line break", map[string]any{"id": "a", "at": at, "input": "GAME\rTV"}, true},
		{"query", map[string]any{"id": "a", "at": at, "soundMode": "?"}, true},
		{"padded mode", map[string]any{"id": "a", "at": at, "soundMode": "DIRECT "}, true},
		{"long input", map[string]any{"id": "a", "at": at, "input": strings.Repeat("A", 64)}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			object := receiver(denonSpec())
			object["status"] = map[string]any{"commands": map[string]any{"route": c.command}}
			errs := validateReceiver(t, object)
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation errors are %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}
