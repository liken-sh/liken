package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// findersOutbox describes how the Deployment of the chord finder has the outbox.
func (w *world) findersOutbox(t *testing.T) string {
	t.Helper()
	pod := stored[deployment](t, w.api, deploymentsKind, chordsKeyInTest).Spec.Template.Spec
	var words []string
	for _, name := range claimsMounted(pod) {
		words = append(words, "claim "+name)
	}
	for _, mount := range pod.Containers[0].VolumeMounts {
		if mount.Name == outboxVolume {
			words = append(words, "at "+mount.MountPath)
			if !mount.ReadOnly {
				words = append(words, "that it can write")
			}
		}
	}
	if slices.Contains(pod.Containers[0].Args, "--outbox") {
		words = append(words, "in the arguments")
	}
	if where := pod.Affinity.NodeAffinity; where != nil {
		for _, term := range where.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
			words = append(words, "only on "+strings.Join(term.MatchFields[0].Values, " "))
		}
	}
	if pod.Affinity.PodAffinity == nil {
		words = append(words, "away from the screen")
	}
	return strings.Join(words, ", ")
}

const (
	anyNode = "claim " + outboxClaim + ", at /outbox, in the arguments"
	oneNode = anyNode + ", only on node-1"
)

func onNoNode(s *studio.Studio) { s.Status.Sources[0].Node = "" }

// The finder has the outbox only for the takes of a song, and never the archive. A claim that
// one node can have must not go to another one, because then no session could start.
func TestHowTheChordFinderHasTheOutbox(t *testing.T) {
	t.Parallel()
	mode := func(mode corev1.PersistentVolumeAccessMode) func(*world) {
		return func(w *world) { w.allow(outboxClaim, mode) }
	}
	for name, test := range map[string]struct {
		change  func(*recording.Recorder)
		prepare func(*world)
		want    string
	}{
		"without layers":        {func(r *recording.Recorder) { r.Spec.Layers = nil }, mode(corev1.ReadWriteMany), ""},
		"for every node":        {layering, mode(corev1.ReadWriteMany), anyNode},
		"for one node":          {layering, mode(corev1.ReadWriteOnce), oneNode},
		"for one pod":           {layering, mode(corev1.ReadWriteOncePod), ""},
		"a claim that is gone":  {layering, func(w *world) { w.api.remove(volumesKind, outboxKey) }, ""},
		"one node, a mixer off": {layering, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPhone(mixerOff) }, oneNode},
		"one unknown node":      {layering, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPhone(onNoNode) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
				w.applyTunerAccess(t)
				w.addPhone()
				test.prepare(w)
				w.offerScreen(t, playingAlong, findingChords("phone"), test.change)
				w.wait(second)
				if got := w.findersOutbox(t); got != test.want {
					t.Errorf("the finder has %q, want %q", got, test.want)
				}
			})
		})
	}
}

// What the finder has changes only when somebody changes the Recorder or the claim, because
// each change starts another pod, and the chords of the live view are gone for a moment.
func TestTheChordFinderKeepsTheOutbox(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.applyTunerAccess(t)
		w.addPhone()
		w.allow(outboxClaim, corev1.ReadWriteOnce)
		w.offerScreen(t, playingAlong, findingChords("phone"), layering)
		w.wait(second)
		expect := func(when, want string) {
			t.Helper()
			if got := w.findersOutbox(t); got != want {
				t.Errorf("%s, the finder has %q, want %q", when, got, want)
			}
		}
		expect("at first", oneNode)
		w.addPhone(mixerOff)
		w.wait(time.Minute)
		expect("with a mixer that is off", oneNode)
		w.addPhone(onNoNode)
		w.wait(time.Minute)
		expect("with a machine that nobody knows", oneNode)
		w.addPhone()
		w.wait(time.Minute)
		before := w.api.count("replace ")
		w.wait(time.Hour)
		if got := w.api.count("replace ") - before; got != 0 {
			t.Errorf("the operator wrote %d objects while nothing happened", got)
		}
		w.setRecorder(func(spec object) { delete(spec, "layers") })
		expect("without layers", "")
	})
}

// A claim that somebody creates later is there after a minute, as for the player.
func TestTheOutboxOfTheChordFinderComesLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.applyTunerAccess(t)
		w.addPhone()
		w.api.remove(volumesKind, outboxKey)
		w.offerScreen(t, playingAlong, findingChords("phone"), layering)
		w.wait(second)
		w.allow(outboxClaim, corev1.ReadWriteMany)
		w.wait(2 * time.Minute)
		if got := w.findersOutbox(t); got != anyNode {
			t.Errorf("the finder has %q, want %q", got, anyNode)
		}
	})
}
