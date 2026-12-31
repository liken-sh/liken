package main

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const tunerKeyInTest = namespace + "/" + recorderName + "-tuner"

func vocalWish() tunerWish {
	return tunerWish{source: sourceName, sourceNode: backingNode, channels: []tunerInput{{1, "kick"}, {11, "vocal"}}}
}

func tuning(r *recording.Recorder) { r.Spec.Tuner = &recording.Tuner{ReferenceHertz: 440} }

func tuningWith(playback string) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Tuner = &recording.Tuner{Playback: playback} }
}

// offerTuner creates a Recorder with a tuner, and runs the operator.
func (w *world) offerTuner(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.offerScreen(t, append([]func(*recording.Recorder){tuning}, changes...)...)
}

func expectTuner(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionTunerReady, status, reason, words...)
}

func (w *world) tunerArguments(t *testing.T) string {
	t.Helper()
	return strings.Join(stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest).Spec.Template.Spec.Containers[0].Args, " ")
}

const practiceTuner = "tuner --source " + sourceName + " --source-node " + backingNode + " --channel 1=kick --channel 3=overhead-left --channel 4=overhead-right --channel 11=vocal"

// Only the claim lets the pod hear the room. It has no token, not for the API server and not for
// audio-api.
func TestThePodOfATuner(t *testing.T) {
	t.Parallel()
	r := practice(tuning)
	pod := tunerPod.deployment(&r, testImages.recorder, vocalWish(), "the-sink").Spec.Template.Spec
	if *pod.AutomountServiceAccountToken || pod.ServiceAccountName != "" || len(pod.Volumes) != 0 || pod.PriorityClassName != "recorder-tuner" {
		t.Errorf("the pod is %+v, want no account, no volume, and the priority recorder-tuner", pod)
	}
	container := pod.Containers[0]
	if claims := claimNames(pod); !slices.Equal(claims, []string{"the-sink"}) || !slices.Equal(container.Resources.Claims, []corev1.ResourceClaim{{Name: "sink", Request: "sink"}}) || pod.ResourceClaims[0].Name != "sink" {
		t.Errorf("the pod has the claims %+v and the container %+v, want the one for the Sink", pod.ResourceClaims, container.Resources.Claims)
	}
	if container.Name != "tuner" || container.Image != testImage || !slices.Equal(container.Args, tunerArguments(vocalWish())) || container.Ports[0].ContainerPort != 8080 {
		t.Errorf("the container is %+v, want the tuner from the recorder's image", container)
	}
	if !*pod.SecurityContext.RunAsNonRoot || *pod.SecurityContext.RunAsUser != recorderUser || pod.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("the security context of the pod is %+v", pod.SecurityContext)
	}
	if limits := container.SecurityContext; *limits.AllowPrivilegeEscalation || !*limits.ReadOnlyRootFilesystem || limits.Capabilities.Drop[0] != "ALL" {
		t.Errorf("the security context is %+v, want no privileges", limits)
	}
	if got := container.Resources; got.Requests.Cpu().String() != tunerCPU || got.Limits.Memory().String() != tunerMemoryLimit || !got.Limits.Cpu().IsZero() {
		t.Errorf("the resources are %+v, want no limit for the processor", got)
	}
	// Only the machine of the Sink can run it, so another pod would wait too.
	if pod.Affinity != nil || !reflect.DeepEqual(pod.Tolerations, playerPod(&r, testImage, playerWish{}, "the-sink").Tolerations) {
		t.Errorf("the affinity is %+v and the tolerations are %+v, want the ones of the player", pod.Affinity, pod.Tolerations)
	}
}

func TestATunerRunsInAPodOfItsOwn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t)
		w.wait(second)
		if got := w.tunerArguments(t); got != practiceTuner {
			t.Errorf("the arguments are %q, want %q", got, practiceTuner)
		}
		if got := w.recorder(t).Status.TunerAddress; !isTuner(got) || !strings.HasSuffix(got, ":8080") {
			t.Errorf("the address is %q, want the one of the pod", got)
		}
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady, "access to the sound of "+sourceName)
		expectNothingPruned(t, clone(w.recorder(t)))
		if w.api.exists(accountsKind, tunerKeyInTest) {
			t.Error("the tuner has an account, and nothing asks for one")
		}
		before := w.api.count("replace ")
		w.wait(time.Hour)
		if got := w.api.count("replace ") - before; got != 0 {
			t.Errorf("the operator wrote %d objects while nothing happened", got)
		}
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "tuner") })
		w.wait(second)
		if w.api.exists(deploymentsKind, tunerKeyInTest) || len(w.claimsFor(t, componentSplitter)) != 0 {
			t.Error("the tuner or its claim stays without spec.tuner")
		}
		if _, found := conditions.Find(w.recorder(t).Status.Conditions, conditionTunerReady); found {
			t.Error("a Recorder without a tuner has a TunerReady condition")
		}
		if got := w.recorder(t).Status.TunerAddress; got != "" {
			t.Errorf("the address is still %q", got)
		}
		if !w.api.exists(deploymentsKind, screenKey) {
			t.Error("the screen went with the tuner")
		}
	})
}

func TestWithoutSpecTunerThereIsNoTuner(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.wait(time.Minute)
		if w.api.exists(deploymentsKind, tunerKeyInTest) || len(w.claimsFor(t, componentSplitter)) != 0 {
			t.Error("the operator made a tuner that nobody asked for")
		}
	})
}

func TestATunerWithoutAScreenGetsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t, func(r *recording.Recorder) { r.Spec.Screen = nil })
		w.wait(time.Minute)
		if _, found := conditions.Find(w.recorder(t).Status.Conditions, conditionTunerReady); found || w.api.exists(deploymentsKind, tunerKeyInTest) {
			t.Error("a Recorder without a screen has a tuner")
		}
	})
}

// hears changes the Sources in the status of a Studio.
func hears(names ...string) func(*studio.Studio) {
	return func(s *studio.Studio) {
		s.Status.Sources = nil
		for _, name := range names {
			s.Status.Sources = append(s.Status.Sources, studio.SourceStatus{Name: "entry", SelectedSource: studio.SelectedSource{Source: name}})
		}
	}
}

func TestWhatATunerMisses(t *testing.T) {
	t.Parallel()
	room := func(changes ...func(*studio.Studio)) func(*world) {
		return func(w *world) { w.api.put(studiosKind, practiceRoom(changes...)) }
	}
	cases := []struct {
		name     string
		playback string
		before   func(*world)
		reason   string
		words    []string
	}{
		{"a Studio without playback", "", room(func(s *studio.Studio) { s.Spec.Playback, s.Status.Playback = nil, nil }), reasonNoPlayback, []string{"The Studio practice-room has no playback", "Add an entry", "spec.playback"}},
		{"no entry with that name", "phones", nil, reasonPlaybackNotFound, []string{"no playback named phones"}},
		{"no Sink", "", room(playsNothing("NoSink", "The Mixer has no Sink", noSink)), reasonPlaybackNotReady, []string{"The Mixer has no Sink"}},
		{"a playback on another node", "", room(func(s *studio.Studio) { s.Status.Playback[0].Node = "node-2" }), reasonPlaybackOnAnotherNode, []string{"node-2", "node-1", "spec.tuner.playback"}},
		{"a Source without a node", "", func(w *world) { w.api.put(sourcesKind, readySource()) }, reasonSourceNotReady, []string{"no PipeWire node", "Check that the audio interface is on"}},
		{"a mixer that is off", "", func(w *world) {
			w.api.put(sourcesKind, readySource())
			w.api.put(studiosKind, practiceRoom(mixerOff, playsNothing("NoSink", "The Mixer has no Sink", noSink)))
		}, reasonStudioNotReady, []string{"no PipeWire node"}},
		{"no Source", "", room(hears()), reasonNoSource, []string{studioName, "Check that the audio interface is on"}},
		{"no Studio", "", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, reasonNoSource, []string{"no Studio named " + studioName}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				orNothing(c.before)(w)
				w.offerTuner(t, tuningWith(c.playback))
				w.wait(second)
				expectTuner(t, w.recorder(t), conditions.False, c.reason, c.words...)
				if w.api.exists(deploymentsKind, tunerKeyInTest) || len(w.claimsFor(t, componentSplitter)) != 0 {
					t.Error("there is a tuner or a claim, want none")
				}
				w.api.put(sourcesKind, readySource(onPipeWire))
				w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
					s.Spec.Playback[0].Name, s.Status.Playback[0].Name = cmp.Or(c.playback, "computer"), cmp.Or(c.playback, "computer")
				}))
				w.wait(second)
				expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
			})
		})
	}
}

// Every program of a Recorder that needs the Sink has the same claim, because a Sink belongs to one
// claim at a time.
func TestATunerSharesTheClaimOfThePlayer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t, tuning)
		before := w.claimsFor(t, componentSplitter)
		for _, key := range []string{playerKey, tunerKeyInTest} {
			if got := claimNames(stored[deployment](t, w.api, deploymentsKind, key).Spec.Template.Spec); len(before) != 1 || !slices.Equal(got, []string{before[0].Name}) {
				t.Errorf("%s has the claims %q, want the one of %+v", key, got, before)
			}
		}
		w.setRecorder(func(spec object) { delete(spec, "layers") })
		if after := w.claimsFor(t, componentSplitter); len(after) != 1 || after[0].UID != before[0].UID {
			t.Errorf("the claims are %+v after the player went, want the same one for the tuner", after)
		}
		w.setRecorder(func(spec object) { delete(spec, "tuner") })
		if left := w.claimsFor(t, componentSplitter); len(left) != 0 {
			t.Errorf("the claims %+v are left, want none", left)
		}
	})
}

// The first entry is only the usual one.
func TestATunerWithAnotherPlayback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
			s.Spec.Playback = append(s.Spec.Playback, studio.Playback{Name: "phones", Mixer: "rack", Channels: []int{1, 2}})
			s.Status.Playback = append(s.Status.Playback, studio.PlaybackStatus{Name: "phones", Node: "node-1", Class: studio.DefaultSinkClass, Selector: "phones", Channels: []int{1, 2}})
		}))
		w.offerTuner(t)
		w.wait(second)
		for _, want := range []string{sinkSelector, "phones"} {
			claims := w.claimsFor(t, componentSplitter)
			if len(claims) != 1 || claims[0].Name != newSinkClaim(new(practice()), sinkWish{studio.DefaultSinkClass, want}).Name {
				t.Errorf("the claims are %+v, want the one for %s", claims, want)
			}
			w.setRecorder(func(spec object) { spec["tuner"] = object{"playback": "phones"} })
		}
	})
}

// A name that is wrong takes nothing away from the others.
func TestAWrongNameInTheInputsOfATuner(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*recording.Recorder)
		reason string
		words  []string
		want   string
	}{
		"the Studio lacks it": {func(r *recording.Recorder) { r.Spec.Tuner.Inputs = []string{"guitar", "vocal"} }, reasonInputNotFound,
			[]string{"spec.tuner.inputs names guitar, and the Studio practice-room has no", "Correct"}, " --channel 11=vocal"},
		"the Recorder doesn't record it": {func(r *recording.Recorder) {
			r.Spec.Tuner.Inputs, r.Spec.Channels.Exclude = []string{"kick", "vocal"}, []string{"kick"}
		}, reasonInputNotRecorded, []string{"kick", "spec.channels", "the screen has no row for it"}, " --channel 11=vocal"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerTuner(t, c.change)
				w.wait(second)
				if got, want := w.tunerArguments(t), "tuner --source "+sourceName+" --source-node "+backingNode+c.want; got != want {
					t.Errorf("the arguments are %q, want %q", got, want)
				}
				expectTuner(t, w.recorder(t), conditions.False, c.reason, c.words...)
				w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["tuner"].(object)["inputs"] = []any{"vocal"} })
				w.wait(second)
				expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
			})
		})
	}
}

// The names of a tuner that runs become ones on two interfaces. control stops listening then, so the
// condition has to say why.
func TestATunerWithInputsOnTwoInterfaces(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t, func(r *recording.Recorder) { r.Spec.Tuner.Inputs = []string{"vocal"} })
		w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
			s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Name: "pocket", Channels: []studio.Channel{{Number: 1, Name: "guitar"}}})
		}))
		w.wait(second)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["tuner"].(object)["inputs"] = []any{"vocal", "guitar"}
		})
		w.wait(5 * second)
		expectTuner(t, w.recorder(t), conditions.False, reasonSeveralSources, "ocal is on rack and guitar is on pocket")
	})
}

func TestWhatReplacesTheTuner(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		act    func(*world)
		want   string
		writes int
	}{
		{"another Source", func(w *world) {
			w.api.put(sourcesKind, readySource(onPipeWire, func(s *audioSource) { s.Metadata.Name = "other" }))
			w.api.put(studiosKind, practiceRoom(hearsRack("other")))
		}, strings.ReplaceAll(practiceTuner, sourceName, "other"), 1},
		{"another name of a channel", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Spec.Sources[0].Channels[4].Name = "trumpet" }))
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"exclude": []any{"snare"}} })
		}, strings.ReplaceAll(practiceTuner, "vocal", "trumpet"), 1},
		{"other channels", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"include": []any{"vocal"}} })
		}, "tuner --source " + sourceName + " --source-node " + backingNode + " --channel 11=vocal", 1},
		{"another reference pitch", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["tuner"] = object{"referenceHertz": 415} })
		}, practiceTuner, 0},
		{"a mixer that is off", func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) }, practiceTuner, 0},
		{"a Source that loses its node", func(w *world) { w.api.put(sourcesKind, readySource()) }, practiceTuner, 0},
		{"a Sink that nobody finds while the mixer is off", func(w *world) {
			w.api.put(studiosKind, practiceRoom(mixerOff, playsNothing("NoSink", "The Mixer has no Sink", noSink)))
		}, practiceTuner, 0},
		{"a Studio that nobody read yet", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Status = studio.StudioStatus{} }))
		}, practiceTuner, 0},
		{"no Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, practiceTuner, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerTuner(t)
				w.wait(second)
				address, before := w.recorder(t).Status.TunerAddress, w.api.count("replace "+deploymentsKind)
				c.act(w)
				w.wait(time.Minute)
				if got := w.tunerArguments(t); got != c.want {
					t.Errorf("the arguments are %q, want %q", got, c.want)
				}
				if got := w.recorder(t).Status.TunerAddress; got == "" || (got == address) != (c.writes == 0) {
					t.Errorf("the address was %s and is %q, want %d new pods", address, got, c.writes)
				}
				if got := w.api.count("replace "+deploymentsKind) - before; got > 2*c.writes {
					t.Errorf("the operator replaced the Deployment %d times, want %d", got, c.writes)
				}
			})
		})
	}
}

// hearsRack gives the mixer another Source.
func hearsRack(name string) func(*studio.Studio) {
	return func(s *studio.Studio) { s.Status.Sources[0].Source = name }
}

func (w *world) tunerImage(t *testing.T) string {
	t.Helper()
	return stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest).Spec.Template.Spec.Containers[0].Image
}

// People update the operator while the mixer is off. The first note of the evening
// shouldn't wait for another pod.
func TestAnUpdateWhileTheMixerIsOffReplacesTheTuner(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(*world){
		"the mixer is off":       func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) },
		"the mixer has no cable": func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff, hearsRack(""))) },
		"no Studio":              func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerTuner(t)
				act(w)
				w.wait(second)
				w.stop()
				w.images.recorder = "example.org/recorder:next"
				w.run(t)
				w.wait(second)
				if got := w.tunerImage(t); got != w.images.recorder {
					t.Errorf("the image of the tuner is %s after the update, want %s", got, w.images.recorder)
				}
				if got := w.tunerArguments(t); got != practiceTuner {
					t.Errorf("the arguments are %q, want the ones of before", got)
				}
				address := w.recorder(t).Status.TunerAddress
				w.api.put(studiosKind, practiceRoom())
				w.wait(second)
				if got := w.recorder(t).Status.TunerAddress; got == "" || got != address {
					t.Errorf("the mixer came on, and the address went from %q to %q, want the same pod", address, got)
				}
			})
		})
	}
}

// The status of a Studio keeps the name of a Source that isn't ready.
func TestAFirstTunerWhileTheMixerIsOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		source string
		want   bool
	}{{"another interface is off", sourceName, true}, {"nobody knows the Source", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(studiosKind, practiceRoom(mixerOff, hearsRack(c.source)))
				w.offerTuner(t)
				w.wait(second)
				if got := w.api.exists(deploymentsKind, tunerKeyInTest); got != c.want {
					t.Fatalf("there is a tuner: %v, want %v", got, c.want)
				}
				w.api.put(studiosKind, practiceRoom())
				w.wait(second)
				if got := w.tunerArguments(t); got != practiceTuner {
					t.Errorf("the arguments are %q, want %q", got, practiceTuner)
				}
			})
		})
	}
}

// A Deployment with the arguments of another release says nothing about the sound.
func TestATunerWithUnknownArgumentsWaitsForTheStudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t)
		w.api.put(studiosKind, practiceRoom(mixerOff))
		w.wait(second)
		w.stop()
		held := stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest)
		held.Spec.Template.Spec.Containers[0].Args = []string{"tuner"}
		w.cluster.tuners.away = true
		w.api.put(deploymentsKind, held)
		w.images.recorder = "example.org/recorder:next"
		w.run(t)
		w.wait(second)
		if got := w.tunerArguments(t); got != "tuner" {
			t.Errorf("the arguments are %q, want them untouched", got)
		}
	})
}

// A node that loses its power says nothing, and Kubernetes marks its pods.
func TestATunerOnANodeThatIsGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t)
		w.wait(second)
		mark := func(status string) {
			w.api.edit(podsKind, tunerKeyInTest+"-1", func(p object) {
				p["spec"].(object)["nodeName"] = "node-1"
				p["status"].(object)["conditions"] = []any{object{"type": "PodScheduled", "status": "True"}, object{"type": "Ready", "status": status}}
			})
			w.wait(second)
		}
		mark("True")
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
		mark("False")
		expectTuner(t, w.recorder(t), conditions.False, reasonTunerUnreachable, recorderName+"-tuner-1", "node-1")
		if got := w.recorder(t).Status.TunerAddress; got != "" {
			t.Errorf("the address is still %q", got)
		}
		w.cluster.tuners.revive()
		w.wait(second)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
	})
}

// The claim can't have a device while the mixer is off, so the pod waits. The person who looks has
// to turn on the mixer, and not to read what the scheduler says.
func TestATunerWaitsForItsMixer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t)
		w.wait(second)
		before := stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest)
		w.api.put(sourcesKind, readySource())
		w.api.put(studiosKind, practiceRoom(mixerOff))
		w.cluster.tuners.kill()
		w.wait(placeLimit + second)
		expectTuner(t, w.recorder(t), conditions.False, reasonStudioNotReady, "no PipeWire node")
		if got := w.recorder(t).Status.TunerAddress; got != "" {
			t.Errorf("the address is %q, want none without a pod that runs", got)
		}
		if after := stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest); after.UID != before.UID || len(w.claimsFor(t, componentSplitter)) != 1 {
			t.Error("the tuner or its claim went with the mixer, want both to wait")
		}
		w.api.put(sourcesKind, readySource(onPipeWire))
		w.api.put(studiosKind, practiceRoom())
		w.cluster.tuners.revive()
		w.wait(second)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
	})
}

func TestWhatTheTunersPodSays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.cluster.tuners.away = true
		w.offerTuner(t)
		w.wait(placeLimit + second)
		expectTuner(t, w.recorder(t), conditions.False, reasonUnschedulable, "Insufficient cpu")
		if got := w.recorder(t).Status.TunerAddress; got != "" {
			t.Errorf("the address is %q, want none without a pod that runs", got)
		}
		w.cluster.tuners.revive()
		w.wait(second)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
	})
}

func TestARefusedTunerIsReported(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[claimsKind] = true
		w.offerTuner(t)
		w.wait(time.Minute)
		expectTuner(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { delete(a.overQuota, claimsKind) })
		w.wait(time.Hour)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
	})
}

func TestATunerWithNothingToHearHasNoPod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
			s.Spec.Instruments = []studio.Instrument{{Name: "synth"}}
		}))
		w.offerTuner(t, func(r *recording.Recorder) { r.Spec.Tuner.Inputs = []string{"synth"} })
		w.wait(second)
		if w.api.exists(deploymentsKind, tunerKeyInTest) {
			t.Error("a tuner runs with nothing to hear")
		}
		expectTuner(t, w.recorder(t), conditions.False, reasonInputNotFound, "synth", "no returns")
	})
}

// lastTuner puts a tuner of the release before into the cluster: a program of the operator's image
// with an account that audio-api knows.
func (w *world) lastTuner(t *testing.T) {
	t.Helper()
	r := w.recorder(t)
	wish := vocalWish()
	held := tunerPod.deployment(&r, testOwnImage, wish, "")
	pod := &held.Spec.Template.Spec
	pod.ResourceClaims, pod.Containers[0].Resources.Claims, pod.ServiceAccountName = nil, nil, held.Name
	pod.Containers[0].Args = []string{"tuner", "--source", sourceName, "--channel", "1=kick", "--channel", "11=vocal"}
	held.Annotations[annotationTemplate] = "of-the-last-release"
	account := &serviceAccount{}
	account.ObjectMeta = tunerPod.meta(&r)
	w.cluster.tuners.away = true
	w.api.put(accountsKind, account)
	w.api.put(deploymentsKind, held)
}

func TestAnUpdateGivesTheTunerAClaimInPlaceOfItsAccount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*world)
		runs   bool
	}{
		"the mixer is on":          {nil, true},
		"another interface is off": {func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) }, true},
		"the mixer is off": {func(w *world) {
			w.api.put(sourcesKind, readySource())
			w.api.put(studiosKind, practiceRoom(mixerOff))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerScreen(t)
				w.stop()
				w.lastTuner(t)
				w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["tuner"] = object{"referenceHertz": 440} })
				orNothing(c.change)(w)
				w.cluster.tuners.away = false
				w.run(t)
				w.wait(second)
				if w.api.exists(accountsKind, tunerKeyInTest) {
					t.Error("the tuner still has its account")
				}
				if got := w.api.exists(deploymentsKind, tunerKeyInTest); got != c.runs {
					t.Fatalf("there is a tuner: %v, want %v", got, c.runs)
				}
				w.api.put(sourcesKind, readySource(onPipeWire))
				w.api.put(studiosKind, practiceRoom())
				w.wait(second)
				pod := stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest).Spec.Template.Spec
				if claims := w.claimsFor(t, componentSplitter); len(claims) != 1 || !slices.Equal(claimNames(pod), []string{claims[0].Name}) || pod.ServiceAccountName != "" || pod.Containers[0].Image != testImage {
					t.Errorf("the pod is %+v with the claims %+v, want the one of this release", pod, claims)
				}
				expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
			})
		})
	}
}

func TestTheNameOfATunerFits(t *testing.T) {
	t.Parallel()
	r := practice(func(r *recording.Recorder) { r.Metadata.Name = strings.Repeat("long-", 40) })
	if got := tunerPod.name(&r); len(got) > maxChildName || !strings.HasSuffix(got, "-tuner") {
		t.Errorf("the name is %q with %d characters, want at most %d", got, len(got), maxChildName)
	}
}
