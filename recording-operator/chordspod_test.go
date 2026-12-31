package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	chordsKeyInTest = namespace + "/" + recorderName + "-chords"
	chordsSource    = "chords --source " + sourceName + " --source-node " + backingNode
	phoneArguments  = chordsSource + " --input phone=17,18 --splitter phone"
)

func findingChords(inputs ...string) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Chords = &recording.Chords{Inputs: inputs} }
}

// findChords creates a Recorder that somebody plays along to, and runs the operator.
func (w *world) findChords(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.addPhone()
	w.offerScreen(t, append([]func(*recording.Recorder){playingAlong, findingChords("phone")}, changes...)...)
	w.wait(second)
}

func (w *world) chordsArguments(t *testing.T) string {
	t.Helper()
	return strings.Join(stored[deployment](t, w.api, deploymentsKind, chordsKeyInTest).Spec.Template.Spec.Containers[0].Args, " ")
}

func expectChords(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionChordsReady, status, reason, words...)
}

func (w *world) expectNoChords(t *testing.T) {
	t.Helper()
	if w.api.exists(deploymentsKind, chordsKeyInTest) || w.api.exists(accountsKind, chordsKeyInTest) {
		t.Error("a chord finder is there")
	}
	if _, found := conditions.Find(w.recorder(t).Status.Conditions, conditionChordsReady); found || w.recorder(t).Status.ChordsAddress != "" {
		t.Errorf("the status is %+v, want no word about a chord finder", w.recorder(t).Status)
	}
}

func TestAChordFinderRunsForTheSongOfAPlayAlong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.findChords(t)
		if got := w.chordsArguments(t); got != phoneArguments {
			t.Errorf("the arguments are %q, want %q", got, phoneArguments)
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "The chord finder has access", sourceName)
		if got := w.recorder(t).Status.ChordsAddress; !strings.Contains(got, "-chords-") || !strings.HasSuffix(got, ":8080") {
			t.Errorf("the address is %q, want the one of the pod", got)
		}
		if w.api.exists(accountsKind, chordsKeyInTest) {
			t.Error("the chord finder has an account, and nothing asks for one")
		}
		expectNothingPruned(t, clone(w.recorder(t)))
		before := w.api.count("replace ")
		w.wait(time.Hour)
		if got := w.api.count("replace ") - before; got != 0 {
			t.Errorf("the operator wrote %d objects while nothing happened", got)
		}

		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "chords") })
		w.wait(second)
		w.expectNoChords(t)
		if !w.api.exists(deploymentsKind, splitterKey) || !w.api.exists(deploymentsKind, screenKey) {
			t.Error("the splitter or the screen went with the chord finder")
		}
	})
}

func TestARecorderWithoutAChordFinder(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*recording.Recorder){
		"no field":  func(r *recording.Recorder) { r.Spec.Chords = nil },
		"no inputs": withChordsModel(chordsModelImage),
		"no screen": func(r *recording.Recorder) { r.Spec.Screen = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.findChords(t, change)
				w.expectNoChords(t)
			})
		})
	}
}

const (
	chordsModelImage = "registry.example.com/chords:1"
	brokenModelImage = "registry.example.com/chords:broken"
)

func usingModel(image string) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Chords.Model.Image = image }
}

func withChordsModel(image string) func(*recording.Recorder) {
	return func(r *recording.Recorder) {
		r.Spec.Chords = &recording.Chords{Model: recording.ChordsModel{Image: image}}
	}
}

func TestAChordFinderWithAModel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.findChords(t, findingChords("phone"), usingModel(chordsModelImage))
		if got := w.chordsArguments(t); got != phoneArguments+" --model /model" {
			t.Errorf("the arguments are %q, want the ones for the phone and the model", got)
		}
		pod := stored[deployment](t, w.api, deploymentsKind, chordsKeyInTest).Spec.Template.Spec
		if len(pod.Volumes) != 1 || len(pod.Containers[0].VolumeMounts) != 1 {
			t.Fatalf("the pod has the volumes %+v, want the model alone", pod.Volumes)
		}
		volume, mount := pod.Volumes[0], pod.Containers[0].VolumeMounts[0]
		if volume.Image == nil || volume.Image.Reference != chordsModelImage || mount.Name != volume.Name || mount.MountPath != "/model" || !mount.ReadOnly {
			t.Errorf("the pod has the volume %+v at %+v, want the image of the model at /model", volume, mount)
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "has access", "uses the model made-up")
		expectNothingPruned(t, clone(w.recorder(t)))
		before := w.api.count("replace ")
		w.wait(time.Hour)
		if got := w.api.count("replace ") - before; got != 0 {
			t.Errorf("the operator wrote %d objects while nothing happened", got)
		}

		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object)["chords"].(object), "model") })
		w.wait(second)
		if got := w.chordsArguments(t); got != phoneArguments {
			t.Errorf("the arguments are %q after the model went, want %q", got, phoneArguments)
		}
		r := w.recorder(t)
		if ready, _ := conditions.Find(r.Status.Conditions, conditionChordsReady); strings.Contains(ready.Message, "model") {
			t.Errorf("the message is %q, want no word about a model", ready.Message)
		}
	})
}

func TestAChordFinderUsesItsOwnModelInPlaceOfABrokenOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.findChords(t, findingChords("phone"), usingModel(brokenModelImage))
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "has access", "can't use the model of "+brokenModelImage, "model.json: format is")
	})
}

func TestTheArgumentsOfAChordFinder(t *testing.T) {
	t.Parallel()
	wish := tunerWish{source: "node-1-usb-mixer", sourceNode: "alsa_input.usb-mixer.pro-input-0", model: modelPath, outbox: outboxClaim,
		inputs: []chordsInput{{"phone", []int{17, 18}, true}, {"guitar", []int{9}, false}}}
	want := exampleArguments(t, "chords-arguments.json")
	if got := chordsArguments(wish); !slices.Equal(got, want) {
		t.Errorf("the arguments are\n%q\nwant\n%q", got, want)
	}
	if got, err := readChordsArguments(want); err != nil || !slices.Equal(chordsArguments(got), want) {
		t.Errorf("the operator reads %+v (%v)", got, err)
	}
	for name, arguments := range map[string][]string{
		"none":                      nil,
		"the ones of a tuner":       exampleArguments(t, "tuner-arguments.json"),
		"no input":                  want[:5],
		"no PipeWire node":          {"chords", "--source", "mixer", "--input", "phone=17"},
		"an input without channels": {"chords", "--source", "mixer", "--source-node", "node", "--input", "phone="},
		"another input's splitter":  append(slices.Clone(want[:7]), "--splitter", "guitar"),
	} {
		if got, err := readChordsArguments(arguments); err == nil {
			t.Errorf("%s: got %+v, want an error", name, got)
		}
	}
}

// The finder has the same pod as the tuner, with a probe and what it reads.
func TestThePodOfAChordFinder(t *testing.T) {
	t.Parallel()
	r := practice(playingAlong, findingChords("phone"))
	wish := tunerWish{source: sourceName, sourceNode: backingNode, inputs: []chordsInput{{"phone", []int{17, 18}, true}}}
	pod := chordsPod.deployment(&r, testImages.recorder, wish, "the-sink").Spec.Template.Spec
	container := pod.Containers[0]
	if container.Name != "chords" || container.Image != testImage || strings.Join(container.Args, " ") != phoneArguments || !slices.Equal(claimNames(pod), []string{"the-sink"}) {
		t.Errorf("the container is %+v with the claims %q, want the chord finder of the recorder's image with the claim", container, claimNames(pod))
	}
	if len(pod.Volumes) != 0 || pod.ServiceAccountName != "" || *pod.AutomountServiceAccountToken {
		t.Errorf("the pod is %+v, want no volume, no account, and no token", pod)
	}
	if got := container.Resources; got.Requests.Cpu().String() != chordsCPU || got.Limits.Memory().String() != chordsMemoryLimit || !got.Limits.Cpu().IsZero() {
		t.Errorf("the resources are %+v, want no limit for the processor", got)
	}
	if probe := container.LivenessProbe; probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/healthz" || probe.HTTPGet.Port.IntValue() != statePort {
		t.Errorf("the probe is %+v, want one for the health of the program", probe)
	}
}

// Each needs the Sink, which belongs to one claim at a time.
func TestTheProgramsOfARecorderShareOneClaim(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.findChords(t, tuning)
		claims := w.claimsFor(t, componentSplitter)
		for _, key := range []string{splitterKey, tunerKeyInTest, chordsKeyInTest} {
			if got := claimNames(stored[deployment](t, w.api, deploymentsKind, key).Spec.Template.Spec); len(claims) != 1 || !slices.Equal(got, []string{claims[0].Name}) {
				t.Errorf("%s has the claims %q, want the one of %+v", key, got, claims)
			}
		}
		for _, field := range []string{"playAlong", "tuner"} {
			w.setRecorder(func(spec object) { delete(spec, field) })
		}
		w.wait(second)
		if left := w.claimsFor(t, componentSplitter); len(left) != 1 || left[0].UID != claims[0].UID {
			t.Errorf("the claims are %+v after the other programs went, want the same one for the chord finder", left)
		}
		w.setRecorder(func(spec object) { delete(spec, "chords") })
		w.expectNoChords(t)
		if left := w.claimsFor(t, componentSplitter); len(left) != 0 {
			t.Errorf("the claims %+v are left, want none", left)
		}
	})
}

func TestWhatAChordFinderMisses(t *testing.T) {
	t.Parallel()
	room := func(changes ...func(*studio.Studio)) func(*world) {
		return func(w *world) { w.api.put(studiosKind, practiceRoom(changes...)) }
	}
	for name, c := range map[string]struct {
		playback string
		before   func(*world)
		reason   string
		words    []string
	}{
		"a Studio without playback":  {"", room(func(s *studio.Studio) { s.Spec.Playback, s.Status.Playback = nil, nil }), reasonNoPlayback, []string{"The Studio practice-room has no playback", "the chord finder", "spec.playback"}},
		"no entry with that name":    {"phones", nil, reasonPlaybackNotFound, []string{"no playback named phones", "the chord finder can't hear anything"}},
		"no Sink":                    {"", room(playsNothing("NoSink", "The Mixer has no Sink", noSink)), reasonPlaybackNotReady, []string{"The Mixer has no Sink"}},
		"a playback on another node": {"", room(func(s *studio.Studio) { s.Status.Playback[0].Node = "node-2" }), reasonPlaybackOnAnotherNode, []string{"node-2", "node-1", "spec.chords.playback"}},
		"a Source without a node":    {"", func(w *world) { w.api.put(sourcesKind, readySource()) }, reasonSourceNotReady, []string{"no PipeWire node", "Check that the audio interface is on"}},
		"no Source":                  {"", room(hears()), reasonNoSource, []string{studioName, "Check that the audio interface is on"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				orNothing(c.before)(w)
				w.offerScreen(t, findingChords("vocal"), func(r *recording.Recorder) { r.Spec.Chords.Playback = c.playback })
				w.wait(second)
				expectChords(t, w.recorder(t), conditions.False, c.reason, c.words...)
				expectNothingPruned(t, clone(w.recorder(t)))
				if w.api.exists(deploymentsKind, chordsKeyInTest) || len(w.claimsFor(t, componentSplitter)) != 0 {
					t.Error("there is a chord finder or a claim, want none")
				}
			})
		})
	}
}

// Until 2026.12.31-005, the finder had an account, with which it heard the room through audio-api.
func TestAnUpdateGivesTheChordFinderAClaimInPlaceOfItsAccount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.stop()
		r := w.recorder(t)
		held := chordsPod.deployment(&r, testOwnImage, tunerWish{}, "")
		pod := &held.Spec.Template.Spec
		pod.ResourceClaims, pod.Containers[0].Resources.Claims, pod.ServiceAccountName = nil, nil, held.Name
		pod.Containers[0].Args = []string{"chords", "--source", sourceName, "--input", "vocal=11"}
		held.Annotations[annotationTemplate] = "of-the-last-release"
		account := &serviceAccount{}
		account.ObjectMeta = chordsPod.meta(&r)
		w.cluster.tuners.away = true
		w.api.put(accountsKind, account)
		w.api.put(deploymentsKind, held)
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["chords"] = object{"inputs": []any{"vocal"}} })
		w.cluster.tuners.away = false
		w.run(t)
		w.wait(second)
		if w.api.exists(accountsKind, chordsKeyInTest) {
			t.Error("the chord finder still has its account")
		}
		next := stored[deployment](t, w.api, deploymentsKind, chordsKeyInTest).Spec.Template.Spec
		if claims := w.claimsFor(t, componentSplitter); len(claims) != 1 || !slices.Equal(claimNames(next), []string{claims[0].Name}) || next.Containers[0].Image != testImage {
			t.Errorf("the pod is %+v with the claims %+v, want the one of this release", next, claims)
		}
		if got, want := w.chordsArguments(t), chordsSource+" --input vocal=11"; got != want {
			t.Errorf("the arguments are %q, want %q", got, want)
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady)
	})
}

func TestWhatAChordFinderNeedsInTheStudio(t *testing.T) {
	t.Parallel()
	phone := func(change func(*studio.Studio)) func(*world) {
		return func(w *world) { w.addPhone(change) }
	}
	cases := []struct {
		name   string
		act    func(*world)
		status conditions.Status
		reason string
		words  string
		want   string
	}{
		{"another number of a channel", phone(func(s *studio.Studio) { s.Spec.Sources[0].Channels[5].Number = 15 }), conditions.True, reasonChordsReady, "",
			strings.Replace(phoneArguments, "17", "15", 1)},
		{"no such name", phone(func(s *studio.Studio) { s.Spec.BackingTracks[0].Name = "tablet" }), conditions.False, reasonInputNotFound,
			"spec.chords.inputs names phone, and the Studio practice-room has no channel, group, instrument, or backing track with that name", ""},
		{"a mixer that is off", phone(mixerOff), conditions.True, reasonChordsReady, "", phoneArguments},
		{"no Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, conditions.False, reasonNoSource, "no Studio named", phoneArguments},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.findChords(t)
				c.act(w)
				w.wait(time.Minute)
				expectChords(t, w.recorder(t), c.status, c.reason, c.words)
				if c.want == "" {
					if w.api.exists(deploymentsKind, chordsKeyInTest) || w.recorder(t).Status.ChordsAddress != "" {
						t.Error("a chord finder runs with nothing to hear")
					}
				} else if got := w.chordsArguments(t); got != c.want {
					t.Errorf("the arguments are %q, want %q", got, c.want)
				}
			})
		})
	}
}

func TestAChordFinderThatCantStart(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		prepare func(*world)
		reason  string
		words   string
	}{
		{"no place on a node", func(w *world) { w.cluster.tuners.away = true }, reasonUnschedulable, "Insufficient cpu"},
		{"a quota that is full", func(w *world) { w.api.overQuota[claimsKind] = true }, reasonCreateRefused, "exceeded quota"},
		{"somebody else's Deployment", func(w *world) {
			w.api.put(deploymentsKind, object{"metadata": object{"name": recorderName + "-chords", "namespace": namespace}})
		}, reasonNameTaken, recorderName + "-chords"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.prepare(w)
				w.findChords(t)
				w.wait(placeLimit + second)
				expectChords(t, w.recorder(t), conditions.False, c.reason, c.words)
				if got := w.recorder(t).Status.ChordsAddress; got != "" {
					t.Errorf("the address is %q without a pod", got)
				}
			})
		})
	}
}

// Every kind of input is the same: a chord finder doesn't need a song to play along to.
func TestTheInputsOfAChordFinder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		inputs []string
		change func(*recording.Recorder)
		want   string
		status conditions.Status
		words  []string
	}{
		"one channel without playAlong":   {[]string{"vocal"}, notPlayingAlong, " --input vocal=11", conditions.True, []string{"has access"}},
		"a phone without playAlong":       {[]string{"phone"}, notPlayingAlong, " --input phone=17,18", conditions.True, []string{"has access"}},
		"every kind, in this order":       {[]string{"synth", "phone", "vocal", "drums"}, nil, " --input synth=3,4 --input phone=17,18 --input vocal=11 --input drums=1,2,3,4 --splitter phone", conditions.True, []string{"has access"}},
		"one side of the phone":           {[]string{"phone-left"}, nil, " --input phone-left=17 --splitter phone-left", conditions.True, []string{"has access"}},
		"a channel that nobody records":   {[]string{"vocal"}, func(r *recording.Recorder) { r.Spec.Channels.Exclude = []string{"vocal"} }, " --input vocal=11", conditions.True, []string{"has access"}},
		"a wrong name beside a right one": {[]string{"guitar", "vocal"}, nil, " --input vocal=11", conditions.False, []string{"names guitar,", "Correct"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addPhone(withSynth)
				w.offerScreen(t, playingAlong, findingChords(c.inputs...), func(r *recording.Recorder) { orSame(c.change)(r) })
				w.wait(second)
				if got, want := w.chordsArguments(t), chordsSource+c.want; got != want {
					t.Errorf("the arguments are %q, want %q", got, want)
				}
				reason := reasonChordsReady
				if c.status == conditions.False {
					reason = reasonInputNotFound
				}
				expectChords(t, w.recorder(t), c.status, reason, c.words...)
				if w.recorder(t).Status.ChordsAddress == "" {
					t.Error("the chord finder has no address")
				}
				expectNothingPruned(t, clone(w.recorder(t)))
			})
		})
	}
}

func notPlayingAlong(r *recording.Recorder) { r.Spec.PlayAlong = nil }

func orSame(change func(*recording.Recorder)) func(*recording.Recorder) {
	if change == nil {
		return func(*recording.Recorder) {}
	}
	return change
}

// The keyboard of an instrument without a return has no sound, so its notes are all there is.
func TestInputsWithoutSoundNeedNoChordFinder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(func(s *studio.Studio) { s.Spec.Instruments[0].Returns = nil })
		w.offerScreen(t, findingChords("synth"))
		w.wait(second)
		if w.api.exists(deploymentsKind, chordsKeyInTest) {
			t.Error("a chord finder runs without a sound to hear")
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "None of the inputs has sound", "The chords of synth come from its notes")
	})
}

// mixerOff changes a Studio as studio-operator does while the mixer is off.
func mixerOff(s *studio.Studio) {
	s.Status.Conditions[0].Status, s.Status.Conditions[0].Reason = "False", "SourceNotReady"
	s.Status.Conditions[0].Message = fmt.Sprintf("rack: The Source %q isn't ready: no PipeWire node", sourceName)
}

func orNothing[T any](act func(T)) func(T) {
	if act == nil {
		return func(T) {}
	}
	return act
}
