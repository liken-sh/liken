package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	otherNamespace = "church"
	otherKey       = otherNamespace + "/choir"
	otherRecorder  = otherKey + "-recorder"
)

// addChoir creates a second Recording of the same interface, in another
// namespace that has a Studio of its own.
func (w *world) addChoir() {
	w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Metadata.Namespace = otherNamespace }))
	w.api.put(recordingsKind, tuesdayPractice(func(r *recording.Recording) {
		r.Metadata.Name, r.Metadata.Namespace, r.Metadata.UID = "choir", otherNamespace, "a-smaller-uid"
	}))
	w.wait(second)
}

func (w *world) choir(t *testing.T) recording.Recording {
	t.Helper()
	return stored[recording.Recording](t, w.api, recordingsKind, otherKey)
}

func TestAnInterfaceRecordsOneSessionAtATime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.addChoir()
		expect(t, w.choir(t), conditionCapturing, conditions.False, reasonSourceHeldByRecording, recordingKey, sourceName, "spec.armed to false")
		if w.api.exists(podsKind, otherRecorder) || w.api.exists(claimsKind, otherKey+"-source") {
			t.Error("the waiting Recording has a pod or a claim, want neither")
		}
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

// Kubernetes gives a claim's device back when no pod uses the claim, so the
// interface is free for a moment while the operator replaces a pod.
func TestAWaitingRecordingCantTakeTheInterfaceOfAReplacedPod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.addChoir()
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		if !w.api.exists(podsKind, recorderKey) || w.api.exists(podsKind, otherRecorder) {
			t.Error("the first Recording has to get its pod back, and the second one has to wait")
		}
	})
}

// The recorder writes what is in its memory while its pod stops, and it
// has the interface until then.
func TestAnEndedRecordingHoldsTheInterfaceUntilItsPodIsGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.addChoir()
		w.cluster.lingers[recorderKey] = true
		w.disarm()
		expect(t, w.choir(t), conditionCapturing, conditions.False, reasonSourceHeldByRecording, "has ended", recordingName+"-recorder")
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		w.say(lineCapturing)
		expect(t, w.choir(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

func TestAnArmedRecordingHoldsAnUnpluggedInterface(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.addChoir()
		w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonUnschedulable)
		expect(t, w.choir(t), conditionCapturing, conditions.False, reasonSourceHeldByRecording, recordingKey, "spec.armed to false")
	})
}

// The UID decides when two snapshots have the same time, so exactly one of
// the two goes first.
func TestTwoSnapshotsOfTheSameTimeHaveAnOrder(t *testing.T) {
	t.Parallel()
	a := &recording.Recording{Metadata: recording.Metadata{UID: "a"}, Status: recording.Status{Snapshot: &recording.Snapshot{}}}
	b := &recording.Recording{Metadata: recording.Metadata{UID: "b"}, Status: recording.Status{Snapshot: &recording.Snapshot{}}}
	if !earlier(a, b) || earlier(b, a) {
		t.Errorf("a before b is %v and b before a is %v, want only the first", earlier(a, b), earlier(b, a))
	}
}
