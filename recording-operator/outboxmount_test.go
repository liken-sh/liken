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
	return strings.Join(words, ", ")
}

const withOutbox = "claim " + outboxClaim + ", at /outbox, in the arguments"

// rackAway has the interface of the sessions gone, so nobody knows its machine.
func rackAway(s *studio.Studio) {
	mixerOff(s)
	s.Status.Sources[0].Source, s.Status.Sources[0].Node = "", ""
}

// addPocket adds an interface with a guitar, which is on this node.
func (w *world) addPocket(node string, changes ...func(*studio.Studio)) {
	const name = "pocket-usb"
	source := readySource(onPipeWire)
	source.Metadata.Name = name
	w.api.put(sourcesKind, source)
	w.addPhone(append([]func(*studio.Studio){func(s *studio.Studio) {
		s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Name: "pocket", Channels: []studio.Channel{{Number: 1, Name: "guitar"}}})
		s.Status.Sources = append(s.Status.Sources, studio.SourceStatus{Name: "pocket", SelectedSource: studio.SelectedSource{Class: "audio-source", Selector: "true", Source: name, Node: node}})
		s.Spec.Playback = append(s.Spec.Playback, studio.Playback{Name: "headphones", Mixer: "pocket", Channels: []int{1, 2}})
		s.Status.Playback = append(s.Status.Playback, studio.PlaybackStatus{Name: "headphones", Sink: name, Node: node, Class: studio.DefaultSinkClass, Selector: "true", Channels: []int{1, 2}})
	}}, changes...)...)
}

func pocketAway(s *studio.Studio) {
	mixerOff(s)
	s.Status.Sources[1].Source, s.Status.Sources[1].Node = "", ""
}

func hearingThePocket(r *recording.Recorder) {
	r.Spec.Chords = &recording.Chords{Inputs: []string{"guitar"}, Playback: "headphones"}
}

// The finder has the outbox only for the takes of a song, and never the archive. A claim that one
// node can have must not go to another one, because then no session could start.
func TestHowTheChordFinderHasTheOutbox(t *testing.T) {
	t.Parallel()
	mode := func(mode corev1.PersistentVolumeAccessMode) func(*world) {
		return func(w *world) { w.allow(outboxClaim, mode) }
	}
	pocket := func(r *recording.Recorder) { layering(r); hearingThePocket(r) }
	for name, test := range map[string]struct {
		change  func(*recording.Recorder)
		prepare func(*world)
		want    string
	}{
		"without layers":                     {func(r *recording.Recorder) { r.Spec.Layers = nil }, mode(corev1.ReadWriteMany), ""},
		"for every node":                     {layering, mode(corev1.ReadWriteMany), withOutbox},
		"for one node":                       {layering, mode(corev1.ReadWriteOnce), withOutbox},
		"for one pod":                        {layering, mode(corev1.ReadWriteOncePod), ""},
		"a claim that is gone":               {layering, func(w *world) { w.api.remove(volumesKind, outboxKey) }, ""},
		"one node, a mixer off":              {layering, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPhone(mixerOff) }, withOutbox},
		"one unknown node":                   {pocket, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPocket("node-1", rackAway) }, ""},
		"one node, on another":               {pocket, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPocket("node-2") }, ""},
		"every node, on another":             {pocket, func(w *world) { mode(corev1.ReadWriteMany)(w); w.addPocket("node-2") }, withOutbox},
		"another interface of the same node": {pocket, func(w *world) { mode(corev1.ReadWriteOnce)(w); w.addPocket("node-1") }, withOutbox},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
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
		expect("at first", withOutbox)
		w.addPhone(mixerOff)
		w.wait(time.Minute)
		expect("with a mixer that is off", withOutbox)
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
		w.addPhone()
		w.api.remove(volumesKind, outboxKey)
		w.offerScreen(t, playingAlong, findingChords("phone"), layering)
		w.wait(second)
		w.allow(outboxClaim, corev1.ReadWriteMany)
		w.wait(2 * time.Minute)
		if got := w.findersOutbox(t); got != withOutbox {
			t.Errorf("the finder has %q, want %q", got, withOutbox)
		}
	})
}

// While nobody knows where one of the two interfaces is, a finder stays as it is.
func TestTheChordFinderOfAnotherInterfaceKeepsWhatItHas(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.allow(outboxClaim, corev1.ReadWriteOnce)
		w.addPocket("node-1")
		w.offerScreen(t, playingAlong, layering, hearingThePocket)
		w.wait(second)
		for _, step := range []struct {
			when, node string
			change     func(*studio.Studio)
			want       string
		}{
			{"on the machine of the session", "node-1", withoutChange, withOutbox},
			{"while nobody knows that machine", "node-1", rackAway, withOutbox},
			{"while its own interface is away", "node-1", pocketAway, withOutbox},
			{"on another machine", "node-2", withoutChange, ""},
			{"on another one, while nobody knows", "node-2", rackAway, ""},
			{"back on the machine of the session", "node-1", withoutChange, withOutbox},
		} {
			w.addPocket(step.node, step.change)
			w.wait(time.Minute)
			if got := w.findersOutbox(t); got != step.want {
				t.Errorf("%s, the finder has %q, want %q", step.when, got, step.want)
			}
		}
	})
}

func withoutChange(*studio.Studio) {}
