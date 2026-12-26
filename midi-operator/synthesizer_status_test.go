package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"testing/synctest"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/midi-operator/roland"
)

// Check the actual JSON kept by the API server. Decoding through a Go
// struct first would hide stale fields that are now empty or null.
func watchReport(t *testing.T, w *world, want synthesizerObject) *unstructured.Unstructured {
	t.Helper()
	obj := stored[map[string]any](t, w.api, synthesizersPath, want.Metadata.Name)
	body, err := json.Marshal(obj)
	must(t, err)
	item := &unstructured.Unstructured{}
	must(t, item.UnmarshalJSON(body))
	got, err := informer.Convert[synthesizerObject](item)
	must(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the watch gave %+v, want the same report as the write response %+v", got, want)
	}
	return item
}

func expectAbsent(t *testing.T, item *unstructured.Unstructured, path ...string) {
	t.Helper()
	value, found, err := unstructured.NestedFieldNoCopy(item.Object, path...)
	must(t, err)
	if found {
		t.Errorf("the API server still has %v at %v", value, path)
	}
}

func TestSynthesizerStatusFollowsTheMode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := synthMatcher(t)
		item := w.matchInstrument(t, onInterface())
		_, err := patchSynthesizer(synthClient(w), nil, nodeManager, &item, func(s *synthesizerObject) bool {
			s.Status.Mode = "Patch"
			s.Status.Selection = &roland.Sound{Group: "PR-B", Number: 10, Name: "String Duo", Channel: 2}
			s.Status.Roland = &roland.Settings{DeviceID: 17, ClockSource: "MIDI", Tempo: 120}
			return true
		})
		must(t, err)
		patch := watchReport(t, w, item)
		expectAbsent(t, patch, "status", "parts")
		expectAbsent(t, patch, "status", "roland", "controlChannel")
		performance := watchReport(t, w, reportSound(t, w, item))
		expectAbsent(t, performance, "status", "selection", "channel")
		expectAbsent(t, performance, "status", "commands")
	})
}
