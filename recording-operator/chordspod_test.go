package main

import (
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

const (
	chordsKeyInTest = namespace + "/" + recorderName + "-chords"
	phoneArguments  = "chords --source " + sourceName + " --input phone=17,18 --splitter phone"
)

func findingChords(inputs ...string) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Chords = &recording.Chords{Inputs: inputs} }
}

// findChords creates a Recorder that somebody plays along to, and runs the operator.
func (w *world) findChords(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.applySoundAccess(t)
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
		w.expectHeard(t, sourceName)
		if got := w.soundSubjects(t); len(got) != 1 || got[0].Name != recorderName+"-chords" {
			t.Errorf("the binding has the subjects %+v, want the chord finder", got)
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
		w.expectHeard(t)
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
		volume, mount := pod.Volumes[len(pod.Volumes)-1], pod.Containers[0].VolumeMounts[len(pod.Volumes)-1]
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

// Whoever reads the token can hear the room. So the chord finder has it and nothing
// else: no access to the API server and no device.
func TestThePodOfAChordFinder(t *testing.T) {
	t.Parallel()
	r := practice(playingAlong)
	wish := tunerWish{source: sourceName, inputs: []chordsInput{{"phone", []int{17, 18}, true}}}
	pod := chordsPod.deployment(&r, testImages.own, wish).Spec.Template.Spec
	if *pod.AutomountServiceAccountToken || pod.ServiceAccountName != recorderName+"-chords" || len(pod.ResourceClaims) != 0 || pod.PriorityClassName != soundPriority {
		t.Errorf("the pod is %+v, want an account of its own, no token for the API server, no device, and the priority %s", pod, soundPriority)
	}
	if !*pod.SecurityContext.RunAsNonRoot || *pod.SecurityContext.RunAsUser != recorderUser || pod.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("the security context of the pod is %+v", pod.SecurityContext)
	}
	near := pod.Affinity.PodAffinity
	if len(near.RequiredDuringSchedulingIgnoredDuringExecution) != 0 || near.PreferredDuringSchedulingIgnoredDuringExecution[0].PodAffinityTerm.TopologyKey != corev1.LabelHostname ||
		!reflect.DeepEqual(near.PreferredDuringSchedulingIgnoredDuringExecution[0].PodAffinityTerm.LabelSelector.MatchLabels, newScreenDeployment(&r, testImages).Spec.Template.Labels) {
		t.Errorf("the affinity is %+v, want a preference for the node of the screen", near)
	}
	for _, key := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		if !slices.ContainsFunc(pod.Tolerations, func(t corev1.Toleration) bool {
			return t.Key == key && t.Effect == corev1.TaintEffectNoExecute && *t.TolerationSeconds <= 15
		}) {
			t.Errorf("the tolerations are %+v, want at most 15 seconds of %s", pod.Tolerations, key)
		}
	}
	container := pod.Containers[0]
	if container.Name != "chords" || container.Image != testOwnImage || strings.Join(container.Args, " ") != phoneArguments {
		t.Errorf("the container is %+v, want the chord finder", container)
	}
	if limits := container.SecurityContext; *limits.AllowPrivilegeEscalation || !*limits.ReadOnlyRootFilesystem || limits.Capabilities.Drop[0] != "ALL" {
		t.Errorf("the security context is %+v, want no privileges", limits)
	}
	if limits := container.Resources.Limits; !limits.Cpu().IsZero() || limits.Memory().IsZero() {
		t.Errorf("the limits are %+v, want one for the memory alone", limits)
	}
	if probe := container.LivenessProbe; probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/healthz" || probe.HTTPGet.Port.IntValue() != statePort {
		t.Errorf("the probe is %+v, want one for the health of the program", probe)
	}
	if len(pod.Volumes) != 1 || len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != audioAccessDir || !container.VolumeMounts[0].ReadOnly {
		t.Fatalf("the volumes are %+v with the mounts %+v, want one for audio-api, read-only", pod.Volumes, container.VolumeMounts)
	}
	sources := pod.Volumes[0].Projected.Sources
	if token := sources[0].ServiceAccountToken; token.Audience != audioAudience || token.Path != audioTokenFile {
		t.Errorf("the token is %+v, want one for %s", token, audioAudience)
	}
	bundle := sources[1].ClusterTrustBundle
	if *bundle.SignerName != "audio.liken.sh/api" || bundle.LabelSelector.MatchLabels["audio.liken.sh/api-ca"] != "true" || bundle.Path != audioAuthorityFile {
		t.Errorf("the authority is %+v, want the one of audio-api", bundle)
	}
	if bundle.Optional == nil || !*bundle.Optional {
		t.Error("without audio-api, the pod would never start")
	}
}

func TestATunerBesideAChordFinder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.findChords(t, tuning)
		w.expectHeard(t, sourceName)
		if got := w.soundSubjects(t); len(got) != 1 || got[0].Name != recorderName+"-chords" {
			t.Errorf("the binding has the subjects %+v, want only the chord finder", got)
		}
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "chords") })
		w.wait(second)
		w.expectNoChords(t)
		w.expectHeard(t)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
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
			"spec.chords.inputs names phone, and the Studio practice-room has no channel, group, instrument, or backing track with that name", phoneArguments},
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
				if got := w.chordsArguments(t); got != c.want {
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
		{"a quota that is full", func(w *world) { w.api.overQuota[accountsKind] = true }, reasonCreateRefused, "exceeded quota"},
		{"somebody else's account", func(w *world) {
			w.api.put(accountsKind, object{"metadata": object{"name": recorderName + "-chords", "namespace": namespace}})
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

func TestAChordFinderWithoutTheManifests(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addPhone()
		w.offerScreen(t, findingChords("phone"))
		w.wait(second)
		expectChords(t, w.recorder(t), conditions.False, reasonAccessMissing, tunerRole, "manifests")
	})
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
				w.applySoundAccess(t)
				w.addPhone(withSynth)
				w.offerScreen(t, playingAlong, findingChords(c.inputs...), func(r *recording.Recorder) { orSame(c.change)(r) })
				w.wait(second)
				if got, want := w.chordsArguments(t), "chords --source "+sourceName+c.want; got != want {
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
		w.applySoundAccess(t)
		w.addSynth(func(s *studio.Studio) { s.Spec.Instruments[0].Returns = nil })
		w.offerScreen(t, findingChords("synth"))
		w.wait(second)
		if w.api.exists(deploymentsKind, chordsKeyInTest) {
			t.Error("a chord finder runs without a sound to hear")
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "None of the inputs has sound", "The chords of synth come from its notes")
	})
}
