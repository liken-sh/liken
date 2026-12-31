package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// Two pods can need one claim at the same moment, and then the scheduler refuses one of them
// until the other one has it.
const beingAllocated = "0/12 nodes are available: resource claim tuesday-practice-pods-midi is in the process of being allocated."

// refusedNow is a pod that the scheduler refuses since now.
func refusedNow(p object) {
	p["spec"].(object)["nodeName"] = ""
	p["status"] = object{"phase": "Pending", "conditions": []any{object{
		"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": beingAllocated, "lastTransitionTime": time.Now().UTC().Format(time.RFC3339),
	}}}
}

func TestAPodThatTheSchedulerPlacesSoonIsNoFault(t *testing.T) {
	t.Parallel()
	for name, pod := range map[string]string{"the listener of the Sequencers": bandListenerKey + "-0", "the listener of the keyboards": listenerKey + "-0", "the recorder of the notes": podsKey, "the screen": screenKey + screenPodSuffix} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.listenToBand(t)
				w.press(followingAClock)
				w.startSequencerListener(t)
				w.startScreenPod(t, screenPodSuffix, running("192.0.2.78"))
				w.api.edit(podsKind, pod, refusedNow)
				w.wait(2 * second)
				if said := w.eventsOf(reasonUnschedulable); len(said) != 0 {
					t.Errorf("after two seconds, the operator reports %q", said)
				}
				w.api.edit(podsKind, pod, func(p object) { p["status"] = running("192.0.2.77") })
				w.wait(time.Minute)
				if said := w.eventsOf(reasonUnschedulable); len(said) != 0 {
					t.Errorf("the pod runs, and the operator reports %q", said)
				}
			})
		})
	}
}

func TestAPodThatTheSchedulerNeverPlacesIsReportedSoon(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.listenToBand(t)
		w.press(followingAClock)
		w.startSequencerListener(t)
		w.api.edit(podsKind, bandListenerKey+"-0", refusedNow)
		w.api.edit(podsKind, podsKey, refusedNow)
		w.wait(placeLimit + time.Millisecond)
		expectLive(t, w.recorder(t), conditions.False, reasonUnschedulable, beingAllocated)
		expect(t, w.recording(t), conditionPodsCaptured, conditions.False, reasonUnschedulable, beingAllocated)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}
