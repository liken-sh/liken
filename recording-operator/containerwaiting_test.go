package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// waitsFor returns the status of a pod on a node whose container the
// kubelet hasn't started.
func waitsFor(reason, message string) object {
	return object{
		"phase":      "Pending",
		"conditions": []any{object{"type": "PodScheduled", "status": "True", "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}},
		"containerStatuses": []any{object{
			"name": recorderContainer, "state": object{"waiting": object{"reason": reason, "message": message}},
		}},
	}
}

// A container that can't start leaves its Job running forever, so the
// condition has to say what the kubelet waits for. The kubelet gives no
// reason for a volume that it can't mount, only an Event of the pod.
func TestAContainerThatCantStartIsReported(t *testing.T) {
	t.Parallel()
	pods := []struct {
		name, key, condition string
		end                  func(*world)
		waits                string
	}{
		{"the recorder", recorderKey, conditionCapturing, func(*world) {}, reasonRecorderStarting},
		{"a Job", archiveKey + "-1", conditionArchived, (*world).disarm, reasonCopying},
	}
	states := []struct {
		name, reason, message string
		// at is the wait after which the condition has to change.
		at    time.Duration
		words []string
	}{
		{"the image can't be pulled", "ImagePullBackOff", "Back-off pulling image", second, []string{"ImagePullBackOff", "Back-off pulling image"}},
		{"a volume can't be mounted", "ContainerCreating", "", startLimit, []string{"hasn't started", "events"}},
	}
	for _, p := range pods {
		for _, state := range states {
			t.Run(p.name+", "+state.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.arm(t)
					p.end(w)
					w.api.edit(podsKind, p.key, func(o object) { o["status"] = waitsFor(state.reason, state.message) })
					w.wait(state.at)
					expect(t, w.recording(t), p.condition, conditions.False, reasonContainerWaiting, state.words...)
				})
			})
		}
		t.Run(p.name+" that has just been placed", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.arm(t)
				p.end(w)
				w.api.edit(podsKind, p.key, func(o object) { o["status"] = waitsFor("ContainerCreating", "") })
				w.wait(startLimit / 2)
				expect(t, w.recording(t), p.condition, conditions.False, p.waits)
			})
		})
	}
}
