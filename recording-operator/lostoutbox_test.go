package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestDiscardingWithoutTheOutboxClaim(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
	}{
		{"before the session ends", func(w *world) { w.api.remove(volumesKind, outboxKey) }},
		{"while an archive waits for it", func(w *world) {
			w.api.remove(volumesKind, outboxKey)
			w.disarm()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				c.before(w)
				w.annotate(annotationDiscardAudio, "true")
				w.delete()
				w.gone(t)
			})
		})
	}
}

// The scheduler refuses the discard's pod, and says so again when the claim
// is gone.
func TestAnOutboxClaimThatGoesAwayDuringADiscard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.unschedulable = "0/3 nodes are available: 3 node(s) had volume node affinity conflict."
		w.annotate(annotationDiscardAudio, "true")
		w.delete()
		w.wait(48 * time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonUnschedulable, "volume node affinity")

		w.api.remove(volumesKind, outboxKey)
		w.api.edit(podsKind, discardKey+"-1", func(p object) {
			p["status"].(object)["conditions"].([]any)[0].(object)["message"] = `persistentvolumeclaim "recording-outbox" not found`
		})
		w.wait(second)
		w.gone(t)
	})
}

// The claim can come back from a backup, so only a person can give up the
// audio.
func TestALostOutboxClaimHoldsTheRecording(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.api.remove(volumesKind, outboxKey)
		w.delete()
		w.wait(48 * time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonOutboxMissing, outboxClaim, annotationDiscardAudio)
	})
}
