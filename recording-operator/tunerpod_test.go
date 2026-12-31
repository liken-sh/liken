package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const tunerKeyInTest = namespace + "/" + recorderName + "-tuner"

func vocalWish() tunerWish {
	return tunerWish{source: sourceName, channels: []tunerInput{{1, "kick"}, {11, "vocal"}}}
}

func (w *world) tunerArguments(t *testing.T) string {
	t.Helper()
	return strings.Join(stored[deployment](t, w.api, deploymentsKind, tunerKeyInTest).Spec.Template.Spec.Containers[0].Args, " ")
}

const practiceTuner = "tuner --source " + sourceName + " --channel 1=kick --channel 3=overhead-left --channel 4=overhead-right --channel 11=vocal"

// Whoever reads the token can hear the room. So the tuner has it and nothing
// else: no access to the API server and no device.
func TestThePodOfATuner(t *testing.T) {
	t.Parallel()
	r := practice(tuning)
	held := tunerPod.deployment(&r, testImages.own, vocalWish())
	pod := held.Spec.Template.Spec
	if *pod.AutomountServiceAccountToken || pod.ServiceAccountName != recorderName+"-tuner" || len(pod.ResourceClaims) != 0 || pod.PriorityClassName != soundPriority {
		t.Errorf("the pod is %+v, want an account of its own, no token for the API server, no device, and the priority %s", pod, soundPriority)
	}
	if !*pod.SecurityContext.RunAsNonRoot || *pod.SecurityContext.RunAsUser != recorderUser || pod.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("the security context of the pod is %+v", pod.SecurityContext)
	}
	screen := newScreenDeployment(&r, testImages).Spec.Template
	near := pod.Affinity.PodAffinity
	if len(near.RequiredDuringSchedulingIgnoredDuringExecution) != 0 || near.PreferredDuringSchedulingIgnoredDuringExecution[0].PodAffinityTerm.TopologyKey != corev1.LabelHostname ||
		!reflect.DeepEqual(near.PreferredDuringSchedulingIgnoredDuringExecution[0].PodAffinityTerm.LabelSelector.MatchLabels, screen.Labels) {
		t.Errorf("the affinity is %+v, want a preference for the node of the screen", near)
	}
	for _, key := range []string{corev1.TaintNodeNotReady, corev1.TaintNodeUnreachable} {
		taint := corev1.Taint{Key: key, Effect: corev1.TaintEffectNoExecute}
		if !slices.ContainsFunc(pod.Tolerations, func(t corev1.Toleration) bool {
			return t.Key == taint.Key && t.Effect == taint.Effect && *t.TolerationSeconds <= 15
		}) {
			t.Errorf("the tolerations are %+v, want at most 15 seconds of %s", pod.Tolerations, key)
		}
	}
	container := pod.Containers[0]
	if limits := container.SecurityContext; *limits.AllowPrivilegeEscalation || !*limits.ReadOnlyRootFilesystem || limits.Capabilities.Drop[0] != "ALL" {
		t.Errorf("the security context is %+v, want no privileges", limits)
	}
	if len(pod.Volumes) != 1 || len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != audioAccessDir || !container.VolumeMounts[0].ReadOnly {
		t.Fatalf("the volumes are %+v with the mounts %+v, want one for audio-api, read-only", pod.Volumes, container.VolumeMounts)
	}
	if got := container.Resources; got.Requests.Cpu().String() != tunerCPU || got.Limits.Memory().String() != tunerMemoryLimit || !got.Limits.Cpu().IsZero() {
		t.Errorf("the resources are %+v, want no limit for the processor", got)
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
		t.Error("without audio-api, the pod would never start, and the screen couldn't say what is missing")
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
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "tuner") })
		w.wait(second)
		if w.api.exists(deploymentsKind, tunerKeyInTest) || w.api.exists(accountsKind, tunerKeyInTest) {
			t.Error("the tuner stays without spec.tuner")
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
		w.applyTunerAccess(t)
		w.offerScreen(t)
		w.wait(time.Minute)
		if w.api.exists(deploymentsKind, tunerKeyInTest) || w.api.exists(accountsKind, tunerKeyInTest) {
			t.Error("the operator made a tuner that nobody asked for")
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
				if got, want := w.tunerArguments(t), "tuner --source "+sourceName+c.want; got != want {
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
		{"another Source", func(w *world) { w.api.put(studiosKind, practiceRoom(hearsRack("other"))) }, strings.ReplaceAll(practiceTuner, sourceName, "other"), 1},
		{"another name of a channel", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Spec.Sources[0].Channels[4].Name = "trumpet" }))
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"exclude": []any{"snare"}} })
		}, strings.ReplaceAll(practiceTuner, "vocal", "trumpet"), 1},
		{"other channels", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"include": []any{"vocal"}} })
		}, "tuner --source " + sourceName + " --channel 11=vocal", 1},
		{"another reference pitch", tunes(415), practiceTuner, 0},
		{"a mixer that is off", func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) }, practiceTuner, 0},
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
				w.images.own = "example.org/operator:next"
				w.run(t)
				w.wait(second)
				if got := w.tunerImage(t); got != w.images.own {
					t.Errorf("the image of the tuner is %s after the update, want %s", got, w.images.own)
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
	}{{"the Studio names the Source", sourceName, true}, {"nobody knows the Source", "", false}} {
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
		w.images.own = "example.org/operator:next"
		w.run(t)
		w.wait(second)
		if got := w.tunerArguments(t); got != "tuner" {
			t.Errorf("the arguments are %q, want them untouched", got)
		}
	})
}

// A node that loses its power says nothing. Kubernetes marks its pods, and
// replaces them after the tolerationSeconds.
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

func TestTheRightsOfADeletedRecorderGo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerTuner(t)
		w.wait(second)
		w.expectHeard(t, sourceName)
		w.api.remove(recordersKind, practiceKey)
		w.wait(second)
		w.expectHeard(t)
		if got := w.tunerSubjects(t); len(got) != 0 {
			t.Errorf("the binding still has the subjects %+v", got)
		}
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
		w.api.overQuota[accountsKind] = true
		w.offerTuner(t)
		w.wait(time.Minute)
		expectTuner(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { delete(a.overQuota, accountsKind) })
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

// Until this release, the screen's pod had the tuner in it. The new operator
// finds that Deployment, and its account in the binding.
func TestAnUpdateMovesTheTunerOutOfTheScreen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.wait(second)
		w.stop()
		w.applyTunerAccess(t)
		w.api.edit(liveAccessKind, tunerRole, func(b object) {
			b["subjects"] = []any{clone(rbacv1.Subject{Kind: "ServiceAccount", Name: recorderName + "-screen", Namespace: namespace})}
		})
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["tuner"] = object{"referenceHertz": 440} })
		w.api.edit(deploymentsKind, screenKey, func(d object) {
			meta(d)["annotations"].(object)[annotationTemplate] = "of-the-last-release"
			pod := d["spec"].(object)["template"].(object)["spec"].(object)
			pod["volumes"] = append(pod["volumes"].([]any), clone(corev1.Volume{Name: audioVolume, VolumeSource: corev1.VolumeSource{Projected: audioAccessVolume()}}))
		})
		w.run(t)
		w.wait(second)
		screen := stored[deployment](t, w.api, deploymentsKind, screenKey)
		if want := newScreenDeployment(new(w.recorder(t)), testImages); !reflect.DeepEqual(screen.Spec, want.Spec) {
			body, _ := json.Marshal(screen.Spec)
			t.Errorf("the screen's Deployment is %s, want the one of this release", body)
		}
		if got := w.tunerSubjects(t); len(got) != 1 || got[0].Name != recorderName+"-tuner" {
			t.Errorf("the binding has the subjects %+v, want only the tuner", got)
		}
		w.expectHeard(t, sourceName)
		expectTuner(t, w.recorder(t), conditions.True, reasonTunerReady)
	})
}

func TestTheNameOfATunerFits(t *testing.T) {
	t.Parallel()
	r := practice(func(r *recording.Recorder) { r.Metadata.Name = strings.Repeat("long-", 40) })
	if got := tunerPod.name(&r); len(got) > maxChildName || !strings.HasSuffix(got, "-tuner") {
		t.Errorf("the name is %q with %d characters, want at most %d", got, len(got), maxChildName)
	}
}
