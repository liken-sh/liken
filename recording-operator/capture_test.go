package main

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

func TestTheClaimRequestsTheSourceOfTheSnapshot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		claim := stored[resourceClaim](t, w.api, claimsKind, claimKey)
		request := claim.Spec.Devices.Requests[0].Exactly
		if request.DeviceClassName != "audio-source" || len(request.Selectors) != 2 {
			t.Fatalf("the claim requests %+v, want the class and two selectors", request)
		}
		if got, want := request.Selectors[0].CEL.Expression, practiceRoom().Status.Sources[0].Selector; got != want {
			t.Errorf("the first selector is %s, want the Studio's %s", got, want)
		}
		if got, want := request.Selectors[1].CEL.Expression, `device.attributes["audio.liken.sh"].?source.orValue("") == "`+sourceName+`"`; got != want {
			t.Errorf("the second selector is %s, want %s", got, want)
		}
		tolerated := request.Tolerations
		if len(tolerated) != 1 || tolerated[0].Key != disconnectedTaint || tolerated[0].Effect != resourceapi.DeviceTaintEffectNoExecute || tolerated[0].TolerationSeconds != nil {
			t.Errorf("the tolerations are %+v, want one for %s without a time limit", tolerated, disconnectedTaint)
		}
	})
}

func TestTheRecordersPodHasNoPrivileges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		spec := stored[pod](t, w.api, podsKind, recorderKey).Spec
		container := spec.Containers[0]
		if *spec.AutomountServiceAccountToken || *spec.SecurityContext.RunAsUser != 1000 || *spec.SecurityContext.FSGroup != 1000 {
			t.Errorf("the pod has the security context %+v and mounts a token: %v, want user and group 1000 and no token", spec.SecurityContext, *spec.AutomountServiceAccountToken)
		}
		if !*container.SecurityContext.ReadOnlyRootFilesystem || *container.SecurityContext.AllowPrivilegeEscalation || container.SecurityContext.Capabilities.Drop[0] != "ALL" {
			t.Errorf("the container's security context is %+v, want nothing allowed", container.SecurityContext)
		}
		if container.Image != testImage || container.Args[0] != "record" || spec.RestartPolicy != corev1.RestartPolicyAlways || *spec.TerminationGracePeriodSeconds != 60 {
			t.Errorf("the pod runs %s %v with the restart policy %s and %d s to stop", container.Image, container.Args, spec.RestartPolicy, *spec.TerminationGracePeriodSeconds)
		}
		// The machine can have the image while the registry is out of reach.
		if container.ImagePullPolicy != corev1.PullIfNotPresent {
			t.Errorf("the image pull policy is %q, want IfNotPresent", container.ImagePullPolicy)
		}
		for _, toleration := range spec.Tolerations {
			if toleration.TolerationSeconds != nil {
				t.Errorf("the toleration of %s ends after %d s, want no limit", toleration.Key, *toleration.TolerationSeconds)
			}
		}
	})
}

// The kernel shares a busy CPU by the requests, and it throttles a
// container that has a limit.
func TestTheRecorderRequestsOneCPUWithoutALimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		resources := stored[pod](t, w.api, podsKind, recorderKey).Spec.Containers[0].Resources
		if got := resources.Requests.Cpu().String(); got != "1" {
			t.Errorf("the recorder requests %s CPU, want 1", got)
		}
		if limit, limited := resources.Limits[corev1.ResourceCPU]; limited {
			t.Errorf("the recorder has a limit of %s CPU, want none", limit.String())
		}
	})
}

// The recorder's own reasons and messages reach the condition unchanged.
func TestTheRecordersReasonsAreReported(t *testing.T) {
	t.Parallel()
	cases := []struct {
		line   int
		reason string
		words  string
	}{
		{lineSignalLost, "SignalLost", "No audio has arrived"},
		{lineOutboxFull, "OutboxFull", "1048576 bytes free"},
		{lineOutboxStalled, "OutboxStalled", "hasn't finished a write"},
	}
	for _, c := range cases {
		t.Run(c.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.say(c.line)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.False, c.reason, c.words)
				expectPhase(t, r, recording.Capturing)
				w.say(lineCapturing)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

// A mute or a volume changes the samples without a sign in the audio.
func TestASourceThatIsAlteredDuringASessionIsReported(t *testing.T) {
	t.Parallel()
	cases := []struct {
		reason string
		change func(*audioSource)
	}{
		{reasonSourceMuted, withMute(true)},
		{reasonSourceVolumeNotUnity, atVolume(50)},
	}
	for _, c := range cases {
		t.Run(c.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.api.put(sourcesKind, readySource(c.change))
				w.wait(second)
				expect(t, w.recording(t), conditionCapturing, conditions.False, c.reason, sourceName)
				w.api.put(sourcesKind, readySource())
				w.wait(second)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

// A sound card that drops samples can add many gaps each second, and the
// status can't follow each one.
func TestManyGapsCauseFewWrites(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		before := w.api.count("status ")
		for gaps := range 60 {
			w.recorders.sayText(fmt.Sprintf(`{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":960000,"sampleRate":48000,"gaps":%d,"gapFrames":%d}`, gaps+1, 480*(gaps+1)))
			w.wait(second)
		}
		if got := w.api.count("status ") - before; got > 7 {
			t.Errorf("60 gaps in a minute caused %d status writes, want at most 7", got)
		}
		w.wait(20 * second)
		if got := *w.recording(t).Status.Gaps; got != 60 {
			t.Errorf("the status has %d gaps, want 60", got)
		}
	})
}

func TestADeletedPodIsReplaced(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		first := stored[pod](t, w.api, podsKind, recorderKey)
		w.api.change(func(a *fakeAPI) { a.requestDelete(podsKind, recorderKey) })
		w.wait(second)
		if second := stored[pod](t, w.api, podsKind, recorderKey); second.UID == first.UID {
			t.Error("the pod is still the first one, want a new one")
		}
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		expectPhase(t, w.recording(t), recording.Capturing)
	})
}

// A pod that is being deleted still has the session's files open, and the
// new one has the same name.
func TestAPodThatStopsIsReplacedWhenItIsGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.lingers[recorderKey] = true
		w.api.change(func(a *fakeAPI) { a.requestDelete(podsKind, recorderKey) })
		w.wait(second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonRecorderStopping, recordingName+"-recorder")
		if got := w.api.count("create pods "); got != 1 {
			t.Errorf("the operator created %d pods, want 1", got)
		}
	})
}

// kubeletEnds puts the recorder's pod in a final phase, as a shutdown of
// the node or an eviction does.
func (w *world) kubeletEnds(phase, reason, message string) {
	w.api.edit(podsKind, recorderKey, func(p object) {
		p["status"] = object{"phase": phase, "reason": reason, "message": message}
	})
	w.wait(second)
}

// A reboot ends the pod, and the claim gets its device again for the new
// one.
func TestTheSessionContinuesAfterTheNodeRestarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.wait(10 * time.Minute)
		w.kubeletEnds("Failed", "Terminated", "Pod was terminated in response to imminent node shutdown.")
		if got := w.api.count("create pods "); got != 2 {
			t.Errorf("the operator created %d pods, want 2", got)
		}
		if claim := stored[resourceClaim](t, w.api, claimsKind, claimKey); claim.Status.Allocation == nil {
			t.Error("the claim has no device, want it allocated again")
		}
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

// The kubelet can refuse each new pod at once, so the operator waits
// longer each time, and says why.
func TestAPodThatTheKubeletKeepsEndingWaits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.kubeletEnds("Failed", "OutOfmemory", "Node didn't have enough resource: memory")
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonRecorderEnded, "OutOfmemory", "a new one starts at")
		w.wait(10 * second)
		w.kubeletEnds("Failed", "OutOfmemory", "Node didn't have enough resource: memory")
		w.wait(10 * second)
		if got := w.api.count("create pods "); got != 2 {
			t.Errorf("the operator created %d pods in the first 20 seconds, want 2", got)
		}
		w.wait(20 * second)
		if got := w.api.count("create pods "); got != 3 {
			t.Errorf("the operator created %d pods, want 3 after the second wait", got)
		}
	})
}

func TestARecorderThatCantBeReachedIsUnknown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		lose  func(*fakeRecorders)
		words string
	}{
		{"the connection is cut", func(f *fakeRecorders) { f.setDown(true) }, "connection refused"},
		{"the stream is silent", func(f *fakeRecorders) { f.change(func() { f.silent = true }) }, "sent nothing for 25s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				c.lose(w.recorders)
				w.wait(time.Minute)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.Unknown, reasonRecorderUnreachable, c.words, "may still be recording")
				expect(t, r, conditionContinuous, conditions.True, reasonNoGaps)
				w.recorders.change(func() { w.recorders.down, w.recorders.silent = false, false })
				w.wait(time.Minute)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

// The operator connects again before anybody has to hear about it.
func TestAShortCutOfTheStreamChangesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		before := w.api.count("")
		w.recorders.setDown(true)
		w.wait(2 * second)
		w.recorders.setDown(false)
		w.wait(10 * second)
		if got := w.api.count(""); got != before {
			t.Errorf("the cut caused %d writes, want none", got-before)
		}
		if w.recorders.opened != 2 {
			t.Errorf("the operator opened %d streams, want 2", w.recorders.opened)
		}
	})
}

// posted returns the reasons of all Events, in order.
func (w *world) posted() []string {
	var reasons []string
	for _, event := range w.api.recorded.List() {
		reasons = append(reasons, event.Reason)
	}
	return reasons
}

// A new process knows nothing about a recorder until the first line, and
// that says nothing about the session. A person or a controller that reads
// False could end one that is being recorded.
func TestANewOperatorKeepsWhatTheLastOneKnew(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		line   int
		status conditions.Status
		reason string
	}{
		{"a session that is recorded", lineCapturing, conditions.True, reasonSavingAudio},
		{"a session without a signal", lineSignalLost, conditions.False, "SignalLost"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.say(c.line)
				w.wait(time.Minute)
				before, writes := w.posted(), w.api.count("status ")

				w.recorders.setDown(true)
				w.restart(t)
				expect(t, w.recording(t), conditionCapturing, c.status, c.reason)
				w.recorders.setDown(false)
				w.wait(5 * second)
				expect(t, w.recording(t), conditionCapturing, c.status, c.reason)
				if got := w.posted(); !slices.Equal(got, before) {
					t.Errorf("the restart changed the Events from %v to %v, want the same", before, got)
				}
				if got := w.api.count("status "); got != writes {
					t.Errorf("the restart caused %d status writes, want none", got-writes)
				}
			})
		})
	}
}

// What the last process knew is too old when the recorder never answers.
func TestANewOperatorThatNeverHearsTheRecorderSaysUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.recorders.setDown(true)
		w.restart(t)
		w.wait(unreachableAfter + 10*second)
		expect(t, w.recording(t), conditionCapturing, conditions.Unknown, reasonRecorderUnreachable, "may still be recording")
	})
}

// No operator saw how the recorder ended, and the audio of that time is
// missing.
func TestARecorderThatStartedAgainWithoutAnOperatorIsAnInterruption(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		event func(*world)
	}{
		{"in the same pod", func(w *world) {
			w.api.edit(podsKind, recorderKey, func(p object) {
				container := p["status"].(object)["containerStatuses"].([]any)[0].(object)
				container["restartCount"] = 1
				container["state"] = object{"running": object{"startedAt": time.Now().UTC().Format(time.RFC3339)}}
			})
		}},
		{"in a new pod", func(w *world) {
			w.api.change(func(a *fakeAPI) { a.requestDelete(podsKind, recorderKey) })
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.stop()
				w.wait(time.Minute)
				w.recorders.setDown(true)
				c.event(w)
				w.run(t)
				expect(t, w.recording(t), conditionCapturing, conditions.False, reasonRecorderStarting)
				w.recorders.setDown(false)
				w.wait(5 * second)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

// A reason such as RecorderRestarting is about a recorder that didn't run.
// When the next operator starts, the recorder runs, so the reason is no
// longer true.
func TestANewOperatorDropsAReasonOfARecorderThatDidntRun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.api.edit(podsKind, recorderKey, func(p object) {
			p["status"] = object{"phase": "Running", "podIP": "music.pod", "containerStatuses": []any{object{
				"name": recorderContainer, "state": object{"waiting": object{"reason": "CrashLoopBackOff", "message": "back-off 10s"}},
				"lastState": object{"terminated": object{"exitCode": 1, "message": "The node is gone"}},
			}}}
		})
		w.wait(second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonRecorderRestarting)

		w.stop()
		w.recorders.setDown(true)
		w.api.edit(podsKind, recorderKey, func(p object) {
			container := p["status"].(object)["containerStatuses"].([]any)[0].(object)
			container["state"] = object{"running": object{"startedAt": time.Now().UTC().Format(time.RFC3339)}}
		})
		w.run(t)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonRecorderStarting)
	})
}

func TestAPodThatCantRunSaysWhy(t *testing.T) {
	t.Parallel()
	container := func(state object) object {
		return object{"phase": "Pending", "podIP": "music.pod", "containerStatuses": []any{merged(object{"name": recorderContainer}, state)}}
	}
	cases := []struct {
		name   string
		status object
		reason string
		words  []string
	}{
		{"no scheduler has seen it", object{"phase": "Pending"}, reasonRecorderStarting, []string{"is starting"}},
		{"the image is missing", container(object{"state": object{"waiting": object{"reason": "ErrImagePull", "message": "not found"}}}), reasonContainerWaiting, []string{"ErrImagePull", "not found"}},
		{"the recorder ended", container(object{
			"state":     object{"waiting": object{"reason": "CrashLoopBackOff", "message": "back-off 10s"}},
			"lastState": object{"terminated": object{"exitCode": 1, "message": "The node is gone"}},
		}), reasonRecorderRestarting, []string{"exit status 1", "The node is gone"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.arm(t)
				w.api.edit(podsKind, recorderKey, func(p object) { p["status"] = c.status })
				w.wait(second)
				expect(t, w.recording(t), conditionCapturing, conditions.False, c.reason, c.words...)
			})
		})
	}
}

func merged(into, patch object) object {
	merge(into, patch)
	return into
}

// The operator can't tell which pod of somebody else has the interface, so
// it repeats what the scheduler says.
func TestAnInterfaceThatIsTakenIsReportedByTheScheduler(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(*fakeAPI) { w.cluster.unplugged = true })
		w.arm(t)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonUnschedulable, "0/3 nodes are available: 3 cannot allocate all claims.")
	})
}

// An interface that moved to another machine has another name there, and
// the scheduler's message doesn't say so.
func TestASourceThatIsGoneIsExplained(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.api.remove(sourcesKind, sourceName)
		w.say(lineSignalLost)
		expect(t, w.recording(t), conditionCapturing, conditions.False, "SignalLost", "create a new one", sourceName)
	})
}

// A recording of the wrong input can't be repeated, so a pod whose claim
// has another device doesn't stay.
func TestAPodWithAnotherDeviceIsDeleted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(*fakeAPI) { w.cluster.allocates = "node-1-webcam" })
		w.arm(t)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonDeviceMismatch, "node-1-webcam", sourceName)
		w.wait(30 * second)
		if created, exists := w.api.count("create pods "), w.api.exists(podsKind, recorderKey); created != 1 || exists {
			t.Errorf("the operator created %d pods, and one exists: %v. Want 1 and none", created, exists)
		}
		w.api.change(func(*fakeAPI) { w.cluster.allocates = "" })
		w.wait(mismatchDelay)
		w.say(lineCapturing)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

// Somebody else's object with a name that the session needs is never
// deleted.
func TestAForeignObjectStays(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, resource, key string }{
		{"a pod", podsKind, recorderKey},
		{"a claim", claimsKind, claimKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(c.resource, object{"metadata": object{"name": c.key[len(namespace)+1:], "namespace": namespace}, "spec": object{}, "status": object{}})
				w.arm(t)
				expect(t, w.recording(t), conditionCapturing, conditions.False, reasonNameTaken, c.key[len(namespace)+1:])
				w.disarm()
				if !w.api.exists(c.resource, c.key) {
					t.Errorf("the operator deleted %s", c.key)
				}
			})
		})
	}
}

// A write that the API server refuses has no event that would start the
// next pass.
func TestAFailedPassIsRepeated(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.refusals = 1 })
		w.arm(t)
		w.wait(retryAfterError)
		w.say(lineCapturing)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}
