package main

import (
	"testing"
	"time"

	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The API server stores a slice a little differently from how the
// operator sent it. That's no reason to write it again, but a taint that
// came or went is.
func TestComparingTheSliceWithWhatTheServerStored(t *testing.T) {
	shared, added := true, metav1.NewTime(time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	taint := resourceapi.DeviceTaint{Key: disconnectedTaint, Effect: resourceapi.DeviceTaintEffectNoSchedule}
	stamped := taint
	stamped.TimeAdded = &added
	sent := resourceapi.Device{Name: "synth", AllowMultipleAllocations: &shared, Taints: []resourceapi.DeviceTaint{taint}}
	cases := []struct {
		name      string
		published resourceapi.Device
		want      bool
	}{
		{"a taint with a time", resourceapi.Device{Name: "synth", AllowMultipleAllocations: &shared, Taints: []resourceapi.DeviceTaint{stamped}}, true},
		{"no sharing", resourceapi.Device{Name: "synth", Taints: []resourceapi.DeviceTaint{taint}}, true},
		{"no taint", resourceapi.Device{Name: "synth", AllowMultipleAllocations: &shared}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sameDevices([]resourceapi.Device{c.published}, []resourceapi.Device{sent}); got != c.want {
				t.Errorf("the devices are the same: %v, want %v", got, c.want)
			}
		})
	}
}
