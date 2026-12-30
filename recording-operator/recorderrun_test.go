package main

import (
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// outboxIsAbsent is the run of an archive that finds no directory of the
// session, in the outbox or in the archive.
func outboxIsAbsent() jobRun {
	return jobRun{exitCode: exitPerson, message: `{"directory":"practice-room/2026-12-21-1915","frames":0,"gaps":0,"gapFrames":0,"archived":[],"failed":[{"reason":"Missing","message":"the outbox has no /outbox/6f1c8a52, and the archive has no session.yaml of this session"}]}`}
}

// pulling sets the recorder's pod to one that is on a node and whose
// container hasn't started.
func (w *world) pulling() {
	w.api.edit(podsKind, recorderKey, func(p object) {
		p["status"] = object{"phase": "Pending", "containerStatuses": []any{object{
			"name": recorderContainer, "state": object{"waiting": object{"reason": "ContainerCreating"}},
		}}}
	})
	w.wait(second)
}

// A Job for this session would need the outbox claim, and the scheduler
// may have refused the recorder's pod because that claim doesn't exist.
func TestASessionWhosePodWasNeverScheduledNeedsNoJob(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		end  func(*world)
	}{
		{"disarmed", (*world).disarm},
		{"deleted", (*world).delete},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
				w.arm(t)
				c.end(w)
				if got := w.commands(); got != "" {
					t.Errorf("the Jobs ran %q, want none", got)
				}
				if c.name == "deleted" {
					w.gone(t)
					return
				}
				expect(t, w.recording(t), conditionArchived, conditions.True, reasonNothingRecorded)
				expectPhase(t, w.recording(t), recording.Finished)
			})
		})
	}
}

// The recorder makes the session's directory when it starts. Without one,
// the session has no audio if no recorder ran, and has lost it otherwise.
func TestWhatAMissingOutboxDirectoryMeans(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world, *testing.T)
		status conditions.Status
		reason string
	}{
		{"the recorder never started", func(w *world, t *testing.T) {
			w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
			w.arm(t)
			// The scheduler places the pod, and the kubelet pulls the image.
			w.api.edit(podsKind, recorderKey, func(p object) { p["spec"].(object)["nodeName"] = "node-1" })
			w.pulling()
		}, conditions.True, reasonNothingRecorded},
		{"the recorder ran without audio", func(w *world, t *testing.T) { w.arm(t) }, conditions.False, reasonMissing},
		{"the recorder ran and the operator never reached it", func(w *world, t *testing.T) {
			w.recorders.setDown(true)
			w.arm(t)
		}, conditions.False, reasonMissing},
		{"the recorder saved audio", func(w *world, t *testing.T) { w.record(t) }, conditions.False, reasonMissing},
		{"the pod went away while no operator ran", func(w *world, t *testing.T) {
			w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
			w.arm(t)
			w.stop()
			w.api.remove(podsKind, recorderKey)
			w.run(t)
		}, conditions.False, reasonMissing},
		{"the recorder started while no operator ran", func(w *world, t *testing.T) {
			w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
			w.arm(t)
			w.stop()
			w.api.edit(podsKind, recorderKey, func(p object) {
				p["spec"].(object)["nodeName"] = "node-1"
				p["status"] = running("music.pod")
			})
			// The next operator starts after the Recording is disarmed.
			w.disarm()
			w.cluster.runs = []jobRun{outboxIsAbsent()}
			w.run(t)
		}, conditions.False, reasonMissing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w, t)
				if !w.api.exists(podsKind, recorderKey) {
					expect(t, w.recording(t), conditionArchived, c.status, c.reason)
					return
				}
				// This pod keeps the scheduler from deciding, so the operator
				// can't take it for one that was never on a node.
				if p := stored[pod](t, w.api, podsKind, recorderKey); p.Spec.NodeName == "" {
					w.api.edit(podsKind, recorderKey, func(p object) { p["spec"].(object)["nodeName"] = "node-1" })
				}
				w.cluster.runs = []jobRun{outboxIsAbsent()}
				w.disarm()
				expect(t, w.recording(t), conditionArchived, c.status, c.reason)
			})
		})
	}
}

// The kubelet can refuse a pod before it starts a container, so such a
// pod leaves no audio.
func TestAPodThatTheKubeletRefusedLeavesNoAudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
		w.arm(t)
		w.kubeletEnds(string(corev1.PodFailed), "OutOfmemory", "Node didn't have enough resource: memory")
		w.wait(10 * second)
		w.disarm()
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonNothingRecorded)
	})
}
