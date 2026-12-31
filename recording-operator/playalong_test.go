package main

import (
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

const (
	splitterKey  = practiceKey + "-splitter"
	partsKey     = practiceKey + "-parts"
	backingModel = "registry.example.com/htdemucs-6s:1"
	backingNode  = "liken.audio.card0-pcm0c"
	sinkSelector = `device.attributes["audio.liken.sh"].?product.orValue("") == "00d4"`
)

// withPhone adds a phone on the channels 17 and 18 of the practice room, whose
// song comes back on 15 and 16.
func withPhone(s *studio.Studio) {
	s.Spec.Sources[0].Channels = append(s.Spec.Sources[0].Channels, studio.Channel{Number: 17, Name: "phone-left"}, studio.Channel{Number: 18, Name: "phone-right"})
	s.Spec.BackingTracks = []studio.BackingTrack{{
		Name: "phone", Channels: []string{"phone-left", "phone-right"}, Playback: "computer",
	}}
	s.Spec.Playback = []studio.Playback{{Name: "computer", Mixer: "rack", Channels: []int{15, 16}}}
	s.Status.BackingTracks = []studio.BackingTrackStatus{{
		Name:     "phone",
		Channels: []studio.BackingChannel{{Channel: "phone-left", Number: 17, Source: "rack"}, {Channel: "phone-right", Number: 18, Source: "rack"}},
	}}
	s.Status.Playback = []studio.PlaybackStatus{{
		Name: "computer", Sink: "node-1-usb-playback", Node: "node-1", Class: studio.DefaultSinkClass, Selector: sinkSelector, Channels: []int{15, 16},
	}}
	s.Status.Conditions = append(s.Status.Conditions, conditions.Condition{
		Type: studio.ConditionBackingTracksReady, Status: conditions.True, ObservedGeneration: 1, Reason: "BackingTracksFound",
		Message: "phone is on phone-left, phone-right, and can come back on computer",
	}, conditions.Condition{
		Type: studio.ConditionPlaybackReady, Status: conditions.True, ObservedGeneration: 1, Reason: "PlaybackFound",
		Message: "computer plays on the channels 15, 16",
	})
}

// addPhone puts the phone into the Studio, and its PipeWire node into the
// Source.
func (w *world) addPhone(changes ...func(*studio.Studio)) {
	w.api.change(func(*fakeAPI) { w.cluster.ports[sinkSelector] = true })
	w.api.put(studiosKind, practiceRoom(append([]func(*studio.Studio){withPhone}, changes...)...))
	w.api.put(sourcesKind, readySource(func(s *audioSource) { s.Status.NodeName = backingNode }))
}

func playingAlong(r *recording.Recorder) {
	r.Spec.PlayAlong = &recording.PlayAlong{BackingTrack: "phone", Model: recording.PlayAlongModel{Image: backingModel}}
}

// startSplitterPod creates the pod that the Deployment controller would. It is
// on a node already, and has the Sink.
func (w *world) startSplitterPod(t *testing.T, status object) {
	t.Helper()
	template := stored[deployment](t, w.api, deploymentsKind, splitterKey).Spec.Template
	spec := clone(template.Spec)
	spec["nodeName"] = "node-1"
	w.api.put(podsKind, object{
		"metadata": object{"name": recorderName + "-splitter-0", "namespace": namespace, "labels": template.Labels},
		"spec":     spec, "status": status,
	})
	w.wait(second)
}

func splitterRuns() object {
	status := running(addressOf(splitterKey + "-0"))
	status["containerStatuses"].([]any)[0].(object)["name"] = splitterContainer
	return status
}

// playAlong creates a Recorder that splits a song, and runs its splitter.
func (w *world) playAlong(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.addPhone()
	w.offerScreen(t, append([]func(*recording.Recorder){playingAlong}, changes...)...)
	w.startSplitterPod(t, splitterRuns())
}

func expectPlayAlong(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionPlayAlongReady, status, reason, words...)
}

// claimsFor returns the claims of a component.
func (w *world) claimsFor(t *testing.T, component string) []resourceClaim {
	t.Helper()
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	var claims []resourceClaim
	for _, each := range w.api.objects[claimsKind] {
		if held := convert[resourceClaim](t, each); held.Labels[labelComponent] == component {
			claims = append(claims, held)
		}
	}
	return claims
}

func TestTheSplitterPlaysTheBackingTrackBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		pod := stored[deployment](t, w.api, deploymentsKind, splitterKey).Spec.Template.Spec
		container := pod.Containers[0]
		want := strings.Fields("run --model /model --source-node " + backingNode + " --in 17,18 --return 15,16 --port 8080 --threads 5")
		if container.Image != testSplitterImage || !slices.Equal(container.Args, want) {
			t.Errorf("the container runs %s %q, want %s %q", container.Image, container.Args, testSplitterImage, want)
		}
		claims := w.claimsFor(t, componentSplitter)
		if len(claims) != 1 {
			t.Fatalf("the splitter has the claims %+v, want one", claims)
		}
		asked := claims[0].Spec.Devices.Requests[0]
		if asked.Exactly.DeviceClassName != studio.DefaultSinkClass || asked.Exactly.Selectors[0].CEL.Expression != sinkSelector {
			t.Errorf("the claim is for %+v, want the Sink of the Studio's status", asked.Exactly)
		}
		if used := pod.ResourceClaims[0].ResourceClaimName; *used != claims[0].Name || len(container.Resources.Claims) != 1 {
			t.Errorf("the pod uses the claim %s, want %s", *used, claims[0].Name)
		}
		r := w.recorder(t)
		expectPlayAlong(t, r, conditions.True, reasonPlayAlongReady, "computer plays on the channels 15, 16")
		if want := addressOf(splitterKey+"-0") + ":8080"; r.Status.SplitterAddress != want {
			t.Errorf("the address of the splitter is %q, want %q", r.Status.SplitterAddress, want)
		}
		status := r.Status.PlayAlong
		if status == nil || status.Image != backingModel || status.Model != "htdemucs_6s" || status.Node != "liken.play-along" || len(status.Parts) != 6 || status.Parts[3] != (recording.PlayAlongPart{Name: "vocals", Key: "v"}) {
			t.Errorf("the status has %+v, want the model of the splitter", status)
		}
		if status.ResourceClaimName != claims[0].Name {
			t.Errorf("the status has the claim %q, want %q", status.ResourceClaimName, claims[0].Name)
		}
		expectNothingPruned(t, clone(r))
	})
}

func TestTheSplittersPodIsConfined(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		pod := stored[deployment](t, w.api, deploymentsKind, splitterKey).Spec.Template.Spec
		held := pod.Containers[0].SecurityContext
		if *pod.AutomountServiceAccountToken || pod.ServiceAccountName != "" || len(pod.Containers[0].Env) != 0 {
			t.Errorf("the pod has a token or a variable: %+v", pod)
		}
		if *pod.SecurityContext.RunAsUser != recorderUser || !*pod.SecurityContext.RunAsNonRoot || pod.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
			t.Errorf("the pod runs with %+v, want the recorder's user", pod.SecurityContext)
		}
		if !*held.ReadOnlyRootFilesystem || *held.AllowPrivilegeEscalation || !slices.Equal(held.Capabilities.Drop, []corev1.Capability{"ALL"}) {
			t.Errorf("the container runs with %+v, want nothing that it can write or gain", held)
		}
		if len(pod.Volumes) != 1 || pod.Volumes[0].Image == nil || pod.Volumes[0].Image.Reference != backingModel || !pod.Containers[0].VolumeMounts[0].ReadOnly {
			t.Errorf("the pod has the volumes %+v, want only the image of the model", pod.Volumes)
		}
	})
}

// withoutField takes a field out of playAlong as a person does.
func withoutField(field string) func(object) {
	return func(r object) { delete(r["spec"].(object)["playAlong"].(object), field) }
}

func TestWhatTurnsPlayingAlongOff(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(object)
	}{
		{"no playAlong", func(r object) { delete(r["spec"].(object), "playAlong") }},
		{"no backing track", withoutField("backingTrack")},
		{"no model", withoutField("model")},
		{"no screen", func(r object) { delete(r["spec"].(object), "screen") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.playAlong(t)
				w.api.edit(recordersKind, practiceKey, c.act)
				w.wait(second)
				r := w.recorder(t)
				if _, found := conditions.Find(r.Status.Conditions, conditionPlayAlongReady); found || r.Status.SplitterAddress != "" || r.Status.PlayAlong != nil {
					t.Errorf("the status is %+v, want nothing about a song", r.Status)
				}
				if left := w.claimsFor(t, componentSplitter); len(left) != 0 || w.api.exists(deploymentsKind, splitterKey) || w.api.exists(rolesKind, partsKey) || w.api.exists(roleBindingsKind, partsKey) {
					t.Errorf("the splitter, its claims %v, or the access of the keys are still there", left)
				}
			})
		})
	}
}

func TestARecorderWithoutPlayAlongHasNoSplitter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addPhone()
		w.offerScreen(t)
		if got := w.api.count("create deployments"); got != 1 {
			t.Errorf("the operator created %d Deployments, want only the screen's", got)
		}
		if w.api.exists(rolesKind, partsKey) {
			t.Error("the screen's pod can change the Recorder")
		}
	})
}

// playsNothing is a Studio whose PlaybackReady is False.
func playsNothing(reason, message string, change func(*studio.PlaybackStatus)) func(*studio.Studio) {
	return func(s *studio.Studio) {
		change(&s.Status.Playback[0])
		conditions.Set(&s.Status.Conditions, conditions.Condition{Type: studio.ConditionPlaybackReady, Status: conditions.False, ObservedGeneration: 1, Reason: reason, Message: message})
	}
}

func noSink(p *studio.PlaybackStatus) { p.Sink, p.Selector, p.Node = "", "", "" }

func TestWhatPlayingAlongMisses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
		reason string
		words  string
	}{
		{"no backing track with that name", func(w *world) {
			w.addPhone(func(s *studio.Studio) { s.Spec.BackingTracks[0].Name, s.Status.BackingTracks[0].Name = "tape", "tape" })
		}, reasonBackingTrackNotFound, "no backing track named phone"},
		{"no backing tracks at all", func(*world) {}, reasonBackingTrackNotFound, "phone"},
		{"no playback", func(w *world) {
			w.addPhone(func(s *studio.Studio) { s.Spec.BackingTracks[0].Playback = "" })
		}, reasonNoPlayback, "can't come back to the mixer"},
		{"a channel that the Studio can't find", func(w *world) {
			w.addPhone(func(s *studio.Studio) {
				s.Status.BackingTracks[0].Channels = nil
				conditions.Set(&s.Status.Conditions, conditions.Condition{Type: studio.ConditionBackingTracksReady, Status: conditions.False, ObservedGeneration: 1, Reason: "ChannelNotFound", Message: "No channel is named phone-left"})
			})
		}, reasonBackingTrackNotReady, "No channel is named phone-left"},
		{"channels on another mixer", func(w *world) {
			w.addPhone(func(s *studio.Studio) { s.Status.BackingTracks[0].Channels[1].Source = "booth" })
		}, reasonBackingTrackNotReady, "can't hear the song"},
		{"no Sink", func(w *world) {
			w.addPhone(playsNothing("NoSink", "The Mixer has no Sink", noSink))
		}, reasonPlaybackNotReady, "The Mixer has no Sink"},
		{"a Sink that isn't ready", func(w *world) {
			w.addPhone(playsNothing("SinkNotReady", "The Sink is Absent", func(p *studio.PlaybackStatus) { p.Selector = "" }))
		}, reasonPlaybackNotReady, "The Sink is Absent"},
		{"no Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, reasonStudioNotFound, studioName},
		{"a Studio that studio-operator hasn't read", func(w *world) {
			w.addPhone(func(s *studio.Studio) { s.Status = studio.StudioStatus{} })
		}, reasonStudioNotReady, ""},
		{"a Source without a node", func(w *world) {
			w.addPhone()
			w.api.put(sourcesKind, readySource())
		}, reasonSourceNotReady, "PipeWire node"},
		{"an image that nobody named", func(w *world) {
			w.addPhone()
			w.images.splitter, w.images.splitterProblem = "", errNoAccess
		}, reasonSplitterImageUnknown, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w)
				w.offerScreen(t, playingAlong)
				expectPlayAlong(t, w.recorder(t), conditions.False, c.reason, c.words)
				if w.api.exists(deploymentsKind, splitterKey) || len(w.claimsFor(t, componentSplitter)) != 0 {
					t.Error("there is a splitter, want none")
				}
				expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
			})
		})
	}
}

func TestWhatTheSplittersPodSays(t *testing.T) {
	t.Parallel()
	const pull = `Back-off pulling image "registry.example.com/htdemucs-6s:1"`
	waits := func(reason, message string) object {
		status := splitterRuns()
		status["phase"] = "Pending"
		status["containerStatuses"].([]any)[0].(object)["state"] = object{"waiting": object{"reason": reason, "message": message}}
		return status
	}
	cases := []struct {
		name   string
		status object
		line   int
		reason string
		words  string
	}{
		{"an image that doesn't pull", waits("ImagePullBackOff", pull), backingLineSilent, reasonContainerWaiting, pull},
		{"a pod that starts", waits("ContainerCreating", ""), backingLineSilent, reasonSplitterStarting, "is starting"},
		{"no node with the Sink", object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "3 cannot allocate all claims"}}}, backingLineSilent, reasonUnschedulable, "3 cannot allocate all claims"},
		{"a model that loads", splitterRuns(), backingLineLoading, reasonSplitterStarting, "loading"},
		{"a splitter that failed", splitterRuns(), backingLineFailed, reasonSplitterFailed, "PipeWire has no node"},
		{"an image without a model", splitterRuns(), backingLineNoModel, reasonSplitterFailed, "model.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addPhone()
				w.recorders.splitter.says(c.line)
				w.offerScreen(t, playingAlong)
				expectPlayAlong(t, w.recorder(t), conditions.False, reasonSplitterStarting)
				w.startSplitterPod(t, c.status)
				w.wait(placeLimit)
				expectPlayAlong(t, w.recorder(t), conditions.False, c.reason, c.words)
			})
		})
	}
}

func TestASplitterThatStopsAnsweringIsUnreachable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		parts := w.recorder(t).Status.PlayAlong
		w.recorders.splitter.change(func() { w.recorders.splitter.down = true })
		w.wait(unreachableAfter + 10*second)
		r := w.recorder(t)
		expectPlayAlong(t, r, conditions.False, reasonSplitterUnreachable, "doesn't answer")
		if !reflect.DeepEqual(r.Status.PlayAlong, parts) {
			t.Errorf("the status has %+v, want what the splitter said before", r.Status.PlayAlong)
		}
		w.recorders.splitter.change(func() { w.recorders.splitter.down = false })
		w.wait(maxReconnect + second)
		expectPlayAlong(t, w.recorder(t), conditions.True, reasonPlayAlongReady)
	})
}

// A song that plays sends twenty lines a second, and starts and stops all the
// time.
func TestABackingTrackWritesNothingToTheStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		before := w.api.count("status recorders")
		for _, line := range []int{backingLineStarting, backingLinePlaying, backingLinePlayingOn, backingLineLate, backingLineSilent} {
			w.recorders.splitter.says(line)
			w.wait(10 * second)
		}
		if got := w.api.count("status recorders"); got != before {
			t.Errorf("the operator wrote the status %d times, want none", got-before)
		}
	})
}

func TestAnotherModelReplacesTheSplitter(t *testing.T) {
	t.Parallel()
	const next = "registry.example.com/other:2"
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		w.api.remove(podsKind, splitterKey+"-0")
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["playAlong"].(object)["model"] = object{"image": next}
		})
		w.wait(second)
		if got := stored[deployment](t, w.api, deploymentsKind, splitterKey).Spec.Template.Spec.Volumes[0].Image.Reference; got != next {
			t.Errorf("the pod has the model %s, want %s", got, next)
		}
		if got := w.recorder(t).Status.PlayAlong; got != nil {
			t.Errorf("the status has %+v, want nothing about the model before", got)
		}
	})
}

// The keys change without many times in an evening. A new pod each time would
// stop the song.
func TestThePartsThatAreOutDontRestartTheSplitter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["playAlong"].(object)["without"] = []any{"vocals", "kazoo"}
		})
		w.wait(second)
		if got := w.api.count("replace deployments"); got != 0 {
			t.Errorf("the operator replaced a Deployment %d times, want never", got)
		}
		expectPlayAlong(t, w.recorder(t), conditions.True, reasonPlayAlongReady, `no part named "kazoo"`)
	})
}

// studio-operator needs a moment after each edit of the Studio. The song must
// not stop for that.
func TestTheSplitterStaysWhileTheStudioIsRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		w.api.edit(studiosKind, namespace+"/"+studioName, func(s object) { s["spec"].(object)["groups"] = nil })
		w.wait(second)
		expectPlayAlong(t, w.recorder(t), conditions.True, reasonPlayAlongReady)
		if !w.api.exists(deploymentsKind, splitterKey) {
			t.Error("the splitter is gone, want it to stay")
		}
	})
}

// The splitter and the listener both have claims of one Recorder, and each
// removes only its own.
func TestTheListenerAndTheSplitterKeepTheirClaims(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addPhone(withSynth)
		w.api.change(func(*fakeAPI) { w.cluster.ports[keysSelector] = true })
		w.offerLive(t, playingAlong)
		w.wait(time.Minute)
		if listener, splitter := w.claimsFor(t, componentListener), w.claimsFor(t, componentSplitter); len(listener) != 1 || len(splitter) != 1 {
			t.Errorf("the listener has %d claims and the splitter %d, want one each", len(listener), len(splitter))
		}
		if created := w.api.count("create resourceclaims"); created != 2 {
			t.Errorf("the operator created %d claims, want 2", created)
		}
	})
}

func TestTheScreenMayChangeOnlyItsOwnRecorder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t)
		rules := stored[role](t, w.api, rolesKind, partsKey).Rules
		want := []rbacv1.PolicyRule{{APIGroups: []string{recording.APIGroup}, Resources: []string{"recorders"}, ResourceNames: []string{recorderName}, Verbs: []string{"patch"}}}
		if !reflect.DeepEqual(rules, want) {
			t.Errorf("the role has the rules %+v, want %+v", rules, want)
		}
		binding := stored[roleBinding](t, w.api, roleBindingsKind, partsKey)
		if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != recorderName+"-parts" || len(binding.Subjects) != 1 || binding.Subjects[0].Name != recorderName+"-screen" {
			t.Errorf("the binding gives %+v to %+v, want the role to the screen", binding.RoleRef, binding.Subjects)
		}
	})
}

// The song plays without the keys, and the screen has to say so.
func TestARefusedRoleKeepsTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[rolesKind] = true
		w.playAlong(t)
		w.wait(time.Minute)
		r := w.recorder(t)
		expectPlayAlong(t, r, conditions.False, reasonCreateRefused, "exceeded quota")
		if r.Status.SplitterAddress == "" || r.Status.PlayAlong == nil {
			t.Errorf("the status is %+v, want the splitter that runs", r.Status)
		}
	})
}

// Somebody who updates only the image has the old manifests.
func TestAnOperatorWithoutTheAccessToRolesStillRecords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.forbidden[rolesKind] = true
		w.playAlong(t)
		expectPlayAlong(t, w.recorder(t), conditions.False, reasonAccessMissing, "Roles")
		w.api.put(recordingsKind, tuesdayPractice())
		w.wait(second)
		w.say(lineCapturing)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "playAlong") })
		w.wait(second)
		if w.api.exists(deploymentsKind, splitterKey) {
			t.Error("the splitter is still there, want it removed")
		}
	})
}
