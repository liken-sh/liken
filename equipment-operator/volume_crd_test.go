package main

import (
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apimachinery/pkg/runtime"
)

func receiverWithVolumeStatus(section string, volume map[string]any) map[string]any {
	object := receiver(denonSpec())
	object["status"] = map[string]any{section: map[string]any{"volume": volume}}
	return object
}

func TestVolumeCommandsAndResultsSurvivePruning(t *testing.T) {
	t.Parallel()
	_, schema := celValidator(t, receiversCRD)
	want := receiver(denonSpec())
	want["status"] = map[string]any{
		"zones": map[string]any{"main": map[string]any{"volumeMax": "100", "volumeMaxFixed": true}},
		"commands": map[string]any{"volume": map[string]any{
			"id": "next", "at": "2026-12-20T12:00:00Z", "level": 0.0, "mute": false,
		}},
		"results": map[string]any{"volume": map[string]any{
			"id": "last", "result": "Rejected", "reason": "AboveMaximum",
		}},
	}
	got := runtime.DeepCopyJSON(want)
	pruning.Prune(got, schema, true)
	mustDeepEqual(t, got, want)
}

func TestVolumeCommandSchema(t *testing.T) {
	t.Parallel()
	const at = "2026-12-20T12:00:00.123Z"
	cases := []struct {
		name    string
		command map[string]any
		wantErr bool
	}{
		{"level only", map[string]any{"id": "a", "at": at, "level": 32.5}, false},
		{"mute only", map[string]any{"id": "a", "at": at, "mute": false}, false},
		{"both zero values", map[string]any{"id": "a", "at": at, "level": 0.0, "mute": false}, false},
		{"no target", map[string]any{"id": "a", "at": at}, true},
		{"missing id", map[string]any{"at": at, "mute": true}, true},
		{"empty id", map[string]any{"id": "", "at": at, "mute": true}, true},
		{"missing time", map[string]any{"id": "a", "mute": true}, true},
		{"invalid time", map[string]any{"id": "a", "at": "later", "mute": true}, true},
		{"negative level", map[string]any{"id": "a", "at": at, "level": -0.5}, true},
		{"above every scale", map[string]any{"id": "a", "at": at, "level": 100.5}, true},
		{"string for mute", map[string]any{"id": "a", "at": at, "mute": "true"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := validateReceiver(t, receiverWithVolumeStatus("commands", c.command))
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation errors are %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}

func TestVolumeCommandAllowsTheTopOfTheWiiMScale(t *testing.T) {
	t.Parallel()
	object := receiver(map[string]any{"wiim": map[string]any{"uuid": "000011112222333344445555"}})
	object["status"] = map[string]any{"commands": map[string]any{"volume": map[string]any{
		"id": "test", "at": "2026-12-20T12:00:00Z", "level": 100.0,
	}}}
	if errs := validateReceiver(t, object); len(errs) != 0 {
		t.Errorf("level 100 on a WiiM failed validation: %v", errs)
	}
}

func TestVolumeResultSchema(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		result  map[string]any
		wantErr bool
	}{
		{"started", map[string]any{"id": "a", "result": "Started"}, false},
		{"sent", map[string]any{"id": "a", "result": "Sent"}, false},
		{"unchanged", map[string]any{"id": "a", "result": "Unchanged"}, false},
		{"rejected", map[string]any{"id": "a", "result": "Rejected", "reason": "Expired"}, false},
		{"failed", map[string]any{"id": "a", "result": "Failed", "reason": "DriverError"}, false},
		{"missing id", map[string]any{"result": "Sent"}, true},
		{"empty id", map[string]any{"id": "", "result": "Sent"}, true},
		{"missing result", map[string]any{"id": "a"}, true},
		{"unknown result", map[string]any{"id": "a", "result": "Confirmed"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := validateReceiver(t, receiverWithVolumeStatus("results", c.result))
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation errors are %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}
