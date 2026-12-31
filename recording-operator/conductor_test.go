package main

import (
	"errors"
	"fmt"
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

const conductorKey = practiceKey + "-conductor"

// midiClockNamed returns a MidiClock on the mixer's machine that somebody can
// send.
func midiClockNamed(name string, changes ...func(object)) object {
	clock := object{
		"metadata": object{"name": name}, "spec": object{},
		"status": object{"node": "node-1", "conditions": []any{object{
			"type": "Ready", "status": "True", "reason": "ClockPublished", "message": "The clock is on node-1", "lastTransitionTime": "2026-12-21T12:00:00Z",
		}}},
	}
	for _, change := range changes {
		change(clock)
	}
	return clock
}

func onNode(name string) func(object) {
	return func(clock object) { clock["status"].(object)["node"] = name }
}

func clockNotReady(clock object) {
	held := clock["status"].(object)["conditions"].([]any)[0].(object)
	held["status"], held["reason"], held["message"] = "False", "NodeNotReady", "The node node-1 isn't ready"
}

func sentByMidiOperator(clock object) {
	clock["spec"].(object)["internal"] = object{"running": true}
}

func runningAlready(clock object) { clock["status"].(object)["running"] = true }

// clockRoom has a Recorder that can send the MidiClock band, and no pod for it.
func (w *world) clockRoom(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.addPhone()
	w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
	w.api.put(midiClocksKind, midiClockNamed(clockName))
	w.offerScreen(t, append([]func(*recording.Recorder){clocking}, changes...)...)
}

func clockSelector(t *testing.T) string { return clockSelectorOf(t, clockName) }

func clockSelectorOf(t *testing.T, name string) string {
	t.Helper()
	return newClockClaim(new(practice()), name).Spec.Devices.Requests[0].Exactly.Selectors[0].CEL.Expression
}

// conduct runs the pod of the conductor too.
func (w *world) conduct(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.clockRoom(t, changes...)
	w.startConductor(t)
	w.followClock(t)
	w.wait(2 * second)
}

func (w *world) startConductor(t *testing.T) {
	t.Helper()
	w.startPod(t, conductorKey, followClockContainer)
	w.api.edit(podsKind, conductorKey+"-0", func(p object) {
		status := p["status"].(object)
		status["containerStatuses"] = append(status["containerStatuses"].([]any), object{"name": conductorContainer, "state": object{"running": object{}}})
	})
	w.wait(second)
}

func (w *world) setClock(act func(clock object)) {
	w.setRecorder(func(spec object) { act(spec["clock"].(object)) })
}

func expectClock(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionClockReady, status, reason, words...)
}

func expectClockStatus(t *testing.T, r recording.Recorder, want recording.ClockStatus) {
	t.Helper()
	got := r.Status.Clock
	if got == nil {
		t.Fatalf("there is no status.clock, want %+v. The conditions are %+v", want, r.Status.Conditions)
	}
	held := *got
	held.Message = ""
	if held != want {
		t.Errorf("status.clock is %+v, want %+v", *got, want)
	}
	if (got.Reason == "") != (got.Message == "") {
		t.Errorf("status.clock has the reason %q and the message %q, want both or none", got.Reason, got.Message)
	}
}

func TestAClockFromTheRecorderToTheStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		expectClock(t, w.recorder(t), conditions.True, reasonClockReady, clockName, "node-1-usb-playback")
		expectClockStatus(t, w.recorder(t), recording.ClockStatus{})

		at := time.Now().UTC().Format(time.RFC3339)
		w.setClock(func(clock object) { clock["startAt"], clock["beatsPerMinute"] = at, 96 })
		expectClockStatus(t, w.recorder(t), recording.ClockStatus{Running: true, StartAt: at, Tempo: recording.Tempo{BeatsPerMinute: 96, Beats: 4, Unit: 4}})
		expectNothingPruned(t, clone(w.recorder(t)))

		w.setClock(func(clock object) { delete(clock, "startAt") })
		if !w.recorder(t).Status.Clock.Running {
			t.Error("the clock doesn't run in its last bar, want that it does")
		}
		w.recorders.conductor.ends()
		w.wait(second)
		expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at})
	})
}

func TestAStartThatDoesNothingSaysWhy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, reason string
		start        func(w *world) string
	}{
		{"too old", reasonStartExpired, func(*world) string { return time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) }},
		{"no Sink", "SinkMissing", func(w *world) string {
			w.recorders.conductor.change(func() { w.recorders.conductor.fails = "SinkMissing" })
			return time.Now().UTC().Format(time.RFC3339)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.conduct(t)
				at := c.start(w)
				w.setClock(func(clock object) { clock["startAt"] = at })
				expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: c.reason})
				expectClock(t, w.recorder(t), conditions.True, reasonClockReady)
				expectNothingPruned(t, clone(w.recorder(t)))
			})
		})
	}
}

// A bar passes every two seconds, and the API server gets nothing for it.
func TestABarIsNoReasonToWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		if !w.recorder(t).Status.Clock.Running {
			t.Fatal("the clock doesn't run")
		}
		before := w.recorder(t).Metadata.ResourceVersion
		for number := range 100 {
			w.recorders.conductor.change(func() { w.recorders.conductor.state.Bar = &conductorBar{Number: number} })
			w.wait(2 * second)
		}
		if after := w.recorder(t).Metadata.ResourceVersion; after != before {
			t.Errorf("the Recorder went from the version %s to %s, want no write", before, after)
		}
	})
}

func TestWhyTheClockIsntReady(t *testing.T) {
	t.Parallel()
	put := func(clock object) func(*world) { return func(w *world) { w.api.put(midiClocksKind, clock) } }
	cases := []struct {
		name   string
		act    func(w *world)
		reason string
		word   string
	}{
		{"midi-operator isn't there", func(w *world) { w.api.change(func(a *fakeAPI) { a.missing[midiClocksKind] = true }) }, reasonMidiClockKindMissing, "Install midi-operator"},
		{"manifests of an earlier release", func(w *world) { w.api.change(func(a *fakeAPI) { a.forbidden[midiClocksKind] = true }) }, reasonAccessMissing, "MidiClocks"},
		{"no answer about the Roles", func(w *world) { w.api.change(func(a *fakeAPI) { a.forbidden[rolesKind] = true }) }, reasonAccessMissing, "Roles"},
		{"no such clock", func(w *world) { w.api.remove(midiClocksKind, clockName) }, reasonMidiClockNotFound, clockName},
		{"a clock that isn't ready", put(midiClockNamed(clockName, clockNotReady)), reasonMidiClockNotReady, "The node node-1 isn't ready"},
		{"a clock on another machine", put(midiClockNamed(clockName, onNode("node-2"))), reasonClockOnAnotherNode, "node-2"},
		{"no such playback", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["clock"].(object)["playback"] = "phones" })
		}, reasonPlaybackNotFound, "phones"},
		{"no such Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, reasonStudioNotFound, studioName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addPhone()
				w.api.put(midiClocksKind, midiClockNamed(clockName))
				w.api.put(recordersKind, practice(clocking))
				c.act(w)
				w.run(t)
				w.wait(time.Minute)
				expectClock(t, w.recorder(t), conditions.False, c.reason, c.word)
				if w.api.exists(deploymentsKind, conductorKey) {
					t.Error("there is a conductor, want none")
				}
				expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
			})
		})
	}
}

// The screen has the same image, so TestAnUnknownControlImageStopsOnlyTheScreen has its side.
func TestAClockNeedsTheImageOfControl(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.images.control, w.images.controlProblem = "", errors.New("set "+controlImageVariable)
		w.addPhone()
		w.api.put(midiClocksKind, midiClockNamed(clockName))
		w.api.put(recordersKind, practice(clocking))
		w.run(t)
		w.wait(time.Minute)
		expectClock(t, w.recorder(t), conditions.False, reasonControlImageUnknown, controlImageVariable)
		expectScreen(t, w.recorder(t), conditions.False, reasonControlImageUnknown, controlImageVariable)
		if w.api.exists(deploymentsKind, conductorKey) {
			t.Error("there is a conductor, want none")
		}
	})
}

// Only one claim can have the port of a clock.
func TestSomethingElseSendsTheClock(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(w *world)
		word string
	}{
		{"midi-operator", func(w *world) {
			w.api.put(midiClocksKind, midiClockNamed(clockName, clockNotReady, sentByMidiOperator))
		}, "spec.internal.running"},
		{"another pod", func(w *world) { w.api.put(midiClocksKind, midiClockNamed(clockName, runningAlready)) }, "Another pod"},
		{"another Recorder", func(w *world) {
			w.api.put(recordersKind, practice(clocking, func(r *recording.Recorder) {
				r.Metadata.Name, r.Metadata.UID, r.Spec.Clock.Playback = "garage", "another", "none"
			}))
		}, "music/garage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.clockRoom(t)
				w.api.change(func(*fakeAPI) { delete(w.cluster.ports, clockSelector(t)) })
				c.act(w)
				w.wait(second)
				template := stored[deployment](t, w.api, deploymentsKind, conductorKey).Spec.Template
				w.api.put(podsKind, object{"metadata": object{"name": recorderName + "-conductor-0", "namespace": namespace, "labels": template.Labels}, "spec": clone(template.Spec)})
				w.wait(placeLimit + second)
				expectClock(t, w.recorder(t), conditions.False, reasonClockSentElsewhere, c.word, clockName)
			})
		})
	}
}

// The clock goes on while midi-operator restarts or a machine is late.
func TestAClockThatIsNotReadyForAMomentKeepsItsConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		w.api.put(midiClocksKind, midiClockNamed(clockName, clockNotReady))
		w.wait(time.Minute)
		if !w.api.exists(podsKind, conductorKey+"-0") || !w.api.exists(deploymentsKind, conductorKey) {
			t.Error("the conductor is gone, want that it stays")
		}
		expectClock(t, w.recorder(t), conditions.False, reasonMidiClockNotReady)
		if !w.recorder(t).Status.Clock.Running {
			t.Errorf("status.clock is %+v, want that the clock runs", w.recorder(t).Status.Clock)
		}
		if len(w.claimsFor(t, componentConductor)) != 1 || len(w.claimsFor(t, componentSplitter)) != 1 {
			t.Error("a claim of the conductor is gone")
		}
	})
}

func TestAConductorThatDoesntAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.clockRoom(t)
		w.startConductor(t)
		expectClock(t, w.recorder(t), conditions.False, reasonConductorStarting, "hasn't answered")
		w.wait(time.Minute)
		expectClock(t, w.recorder(t), conditions.False, reasonConductorUnreachable, "connection refused")
		if held := w.recorder(t).Status.Clock; held != nil {
			t.Errorf("status.clock is %+v, want none", held)
		}
	})
}

// The first line of the conductor can arrive before the watch has delivered what
// the operator wrote a moment ago. The older copy of the Recorder then says what
// is true again, and it isn't what the API server has.
func TestTheOperatorStartsAgainWhileTheClockRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		expectClock(t, w.recorder(t), conditions.True, reasonClockReady)
		w.api.change(func(a *fakeAPI) { a.watchDelay = 50 * time.Millisecond })
		w.restart(t)
		w.wait(time.Minute)
		expectClock(t, w.recorder(t), conditions.True, reasonClockReady)
		if held := w.recorder(t).Status.Clock; held == nil || !held.Running {
			t.Errorf("status.clock is %+v, want that the clock runs", held)
		}
	})
}

func TestTheProgramThatSendsTheClockDoesntStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		w.recorders.conductor.change(func() { w.recorders.conductor.down = true })
		w.wait(second)
		expectClock(t, w.recorder(t), conditions.False, reasonConductorStarting, "hasn't answered yet")
		w.api.edit(podsKind, conductorKey+"-0", func(p object) {
			p["status"].(object)["containerStatuses"].([]any)[1].(object)["state"] = object{"waiting": object{"reason": "CrashLoopBackOff", "message": "back-off 5m0s"}}
		})
		w.wait(second)
		expectClock(t, w.recorder(t), conditions.False, reasonContainerWaiting, "CrashLoopBackOff")
	})
}

func TestTheClockIsTakenOutOfTheRecorder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		w.setClock(func(clock object) { delete(clock, "name"); delete(clock, "playback") })
		w.api.remove(podsKind, conductorKey+"-0")
		w.wait(second)
		if left := w.created(); slices.ContainsFunc(left, func(each string) bool {
			return strings.Contains(each, "-conductor") || strings.Contains(each, "claims")
		}) {
			t.Errorf("the objects %q are left, want none of the conductor", left)
		}
		r := w.recorder(t)
		if _, found := conditions.Find(r.Status.Conditions, conditionClockReady); found || r.Status.Clock != nil {
			t.Errorf("the status is %+v, want nothing about a clock", r.Status)
		}
	})
}

// PipeWire of another interface is in another claim, and a claim can't change.
func TestAnotherSinkReplacesTheConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		before := stored[deployment](t, w.api, deploymentsKind, conductorKey).Annotations[annotationTemplate]
		w.api.put(studiosKind, practiceRoom(withPhone, func(s *studio.Studio) { s.Status.Playback[0].Selector = "another" }))
		w.wait(second)
		after := stored[deployment](t, w.api, deploymentsKind, conductorKey)
		if after.Annotations[annotationTemplate] == before {
			t.Error("the Deployment is the same, want one with the claim for the other Sink")
		}
		if want := newSinkClaim(new(practice()), sinkWish{studio.DefaultSinkClass, "another"}).Name; !slices.Contains(claimNames(after.Spec.Template.Spec), want) {
			t.Errorf("the claims are %q, want %s", claimNames(after.Spec.Template.Spec), want)
		}
	})
}

func TestTheSinksClaimStaysWhileSomethingNeedsIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.clockRoom(t, playingAlong, layering)
		before := w.claimsFor(t, componentSplitter)
		for _, field := range []string{"playAlong", "layers"} {
			w.setRecorder(func(spec object) { delete(spec, field) })
			if after := w.claimsFor(t, componentSplitter); len(before) != 1 || len(after) != 1 || after[0].UID != before[0].UID {
				t.Errorf("without %s, the claims were %+v and are %+v, want the same one", field, before, after)
			}
		}
		w.setRecorder(func(spec object) { delete(spec, "clock") })
		if left := w.claimsFor(t, componentSplitter); len(left) != 0 {
			t.Errorf("the claims %+v are left, want none", left)
		}
	})
}

// A cluster without a PriorityClass or without room has a session all the same.
func TestASessionStartsWhateverTheClockDoes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(a *fakeAPI)
	}{
		{"no MidiClock kind", func(a *fakeAPI) { a.missing[midiClocksKind] = true }},
		{"no answer about the clocks", func(a *fakeAPI) { a.unanswered[midiClocksKind] = true }},
		{"no Deployment allowed", func(a *fakeAPI) { a.overQuota[deploymentsKind] = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addPhone()
				w.api.put(recordersKind, practice(clocking, startsAt(0)))
				w.api.change(c.act)
				w.record(t)
				expect(t, w.recording(t), conditionCapturing, conditions.True, "SavingAudio")
			})
		})
	}
}

func TestThePodOfAConductor(t *testing.T) {
	t.Parallel()
	r := practice(clocking)
	pod := newConductorDeployment(&r, testImages, "the-sink", "the-clock").Spec.Template.Spec
	if *pod.AutomountServiceAccountToken || pod.ServiceAccountName != recorderName+"-conductor" || pod.PriorityClassName != conductorPriority || !*pod.SecurityContext.RunAsNonRoot {
		t.Errorf("the pod is %+v, want an account of its own, no token in every container, and the priority %s", pod, conductorPriority)
	}
	mounts := func(c corev1.Container) (names []string) {
		for _, each := range c.VolumeMounts {
			names = append(names, each.Name)
		}
		return names
	}
	follow, conduct := pod.Containers[0], pod.Containers[1]
	if follow.Image != testControlImage || !slices.Equal(follow.Args, []string{"follow-clock"}) || !slices.Equal(mounts(follow), []string{conductorVolume, tokenVolume}) || follow.Resources.Claims != nil {
		t.Errorf("follow-clock is %+v, want the image of control, the token, and no device", follow)
	}
	if conduct.Image != testImage || !slices.Equal(conduct.Args, []string{"conduct", "--socket", "/run/conductor/clock.sock"}) || !slices.Equal(mounts(conduct), []string{conductorVolume}) || len(conduct.Resources.Claims) != 2 {
		t.Errorf("the conductor is %+v, want the recorder's image, both devices, and no token", conduct)
	}
	if got := conduct.Resources.Requests.Cpu(); got.MilliValue() < 100 {
		t.Errorf("the conductor requests %s of a processor, want 100m or more, so that its ticks are in time on a busy machine", got)
	}
	for _, each := range pod.Containers {
		if limits := each.SecurityContext; *limits.AllowPrivilegeEscalation || !*limits.ReadOnlyRootFilesystem || limits.Capabilities.Drop[0] != "ALL" || !each.Resources.Limits.Cpu().IsZero() {
			t.Errorf("the container %s is %+v, want no privileges and no limit for the processor", each.Name, each)
		}
	}
}

func TestFollowClockCanReadOnlyItsOwnRecorder(t *testing.T) {
	t.Parallel()
	rules := newConductorRole(new(practice(clocking))).Rules
	if got, want := fmt.Sprintf("%+v", rules), "[{Verbs:[list watch] APIGroups:[recording.liken.sh] Resources:[recorders] ResourceNames:[practice] NonResourceURLs:[]}]"; got != want {
		t.Errorf("the rules are %s, want %s", got, want)
	}
}

// The driver of midi-operator makes the variable's name from the request's.
func TestTheClaimForTheClock(t *testing.T) {
	t.Parallel()
	claim := newClockClaim(new(practice(clocking)), clockName)
	request := claim.Spec.Devices.Requests[0]
	want := `device.attributes["midi.liken.sh"].?clock.orValue("") == "band" && device.attributes["midi.liken.sh"].?direction.orValue("") == "Destination"`
	if request.Name != "clock" || request.Exactly.DeviceClassName != "midi-program" || clockSelector(t) != want {
		t.Errorf("the request is %+v with the selector %s, want %s", request, clockSelector(t), want)
	}
}

// replaceConductor ends both containers and runs them in a new pod, which knows
// nothing, after a time.
func (w *world) replaceConductor(t *testing.T, after time.Duration) {
	t.Helper()
	w.loseConductor()
	w.wait(after)
	w.startAnotherConductor(t)
}

func (w *world) loseConductor() {
	conductor := w.recorders.conductor
	conductor.change(func() { conductor.down = true })
	conductor.stop()
	w.api.remove(podsKind, conductorKey+"-0")
}

func (w *world) startAnotherConductor(t *testing.T) {
	t.Helper()
	conductor := w.recorders.conductor
	conductor.change(func() {
		conductor.state, conductor.got, conductor.down = conductorState{State: conductorStopped}, nil, false
	})
	// The operator reads the state of the program that is there when the pod is.
	w.followClock(t)
	w.startConductor(t)
	w.wait(2 * second)
}

// The pod of a clock that runs, or waits for the Sink, is replaced within the 10 seconds
// of its start.
func TestAnotherPodDoesntStartTheSameStartAgain(t *testing.T) {
	t.Parallel()
	for _, state := range []string{conductorRunning, conductorStarting} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.conduct(t, startsAt(0))
				at := w.recorder(t).Spec.Clock.StartAt
				w.recorders.conductor.change(func() { w.recorders.conductor.state.State = state })
				w.wait(second)
				w.replaceConductor(t, second)
				if got := w.recorders.conductor.commands(); len(got) != 0 {
					t.Errorf("the conductor in the second pod got %q, want nothing", got)
				}
				expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: reasonConductorRestarted})
			})
		})
	}
}

func TestAnotherPodKeepsWhyTheClockEnded(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"SinkLost", "Ending"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.conduct(t, startsAt(0))
				at := w.recorder(t).Spec.Clock.StartAt
				w.wait(5 * time.Minute)
				w.recorders.conductor.change(func() {
					w.recorders.conductor.state = conductorState{State: conductorStopped, Run: at, Reason: reason, Message: "said by the conductor"}
				})
				w.wait(second)
				expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: reason})
				w.replaceConductor(t, 3*second)
				expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: reason})
			})
		})
	}
}

// follow-clock starts again when the time of a refused start has come.
func TestAStartThatWasTooEarlyNeverStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(-time.Minute))
		at := w.recorder(t).Spec.Clock.StartAt
		expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: reasonStartTooEarly})
		w.wait(50 * second)
		// Only follow-clock's container starts again.
		w.recorders.conductor.stop()
		w.followClock(t)
		w.wait(2 * second)
		if got := w.recorders.conductor.commands(); len(got) != 0 {
			t.Errorf("the conductor got %q for a start that was refused a minute ago, want nothing", got)
		}
	})
}

// A pod that dies before anybody heard of the start did nothing with it. The next one
// can still start the clock, because somebody asked for it just now.
func TestAnotherPodTakesAStartThatNobodyActedOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t)
		w.recorders.conductor.change(func() { w.recorders.conductor.down = true })
		w.recorders.conductor.stop()
		at := time.Now().UTC().Format(time.RFC3339Nano)
		w.setClock(func(clock object) { clock["startAt"] = at })
		w.replaceConductor(t, second)
		if got, want := w.recorders.conductor.commands(), startCommand(at, usualTempo); len(got) != 1 || got[0] != want {
			t.Errorf("the conductor in the second pod got %q, want %s", got, want)
		}
		expectClockStatus(t, w.recorder(t), recording.ClockStatus{Running: true, StartAt: at, Tempo: recording.UsualTempo})
	})
}

// An operator from before status.lastStart wrote the status, or the field was cut from
// it, while the clock runs.
func TestAJamOutlastsAnUpgrade(t *testing.T) {
	t.Parallel()
	forget := func(w *world) {
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["status"].(object), "lastStart") })
	}
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		at := w.recorder(t).Spec.Clock.StartAt
		commands := w.recorders.conductor.commands()
		w.wait(time.Minute)
		w.stop()
		forget(w)
		w.recorders.conductor.stop()
		w.followClock(t)
		w.wait(2 * second)
		if got := w.recorders.conductor.commands(); len(got) != len(commands) {
			t.Errorf("the conductor got %q, want nothing after %q", got, commands)
		}
		w.run(t)
		w.wait(2 * second)
		held := w.recorder(t)
		expectClockStatus(t, held, recording.ClockStatus{Running: true, StartAt: at, Tempo: recording.UsualTempo})
		if held.Status.LastStart == nil || held.Status.LastStart.StartAt != at {
			t.Errorf("status.lastStart is %+v, want the start of %s", held.Status.LastStart, at)
		}
		expectNothingPruned(t, clone(held))
	})
}

// An operator from before status.lastStart wrote the status, and the upgrade replaces the
// conductor's pod too. This version finds no program that could say what it did.
func TestAnUpgradeThatReplacesThePodStartsNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// ended is what the first conductor says before it goes.
		ended conductorState
		want  string
	}{
		{"while the clock runs", conductorState{State: conductorRunning, Tempo: recording.UsualTempo}, reasonConductorRestarted},
		{"after the clock ended by itself", conductorState{State: conductorStopped, Reason: "SinkLost", Message: "said by the conductor"}, "SinkLost"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.conduct(t, startsAt(0))
				at := w.recorder(t).Spec.Clock.StartAt
				c.ended.Run = at
				w.recorders.conductor.change(func() { w.recorders.conductor.state = c.ended })
				w.wait(second)
				w.stop()
				w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["status"].(object), "lastStart") })
				w.loseConductor()
				w.run(t)
				w.wait(second)
				w.startAnotherConductor(t)
				if got := w.recorders.conductor.commands(); len(got) != 0 {
					t.Errorf("the conductor in the second pod got %q, want nothing", got)
				}
				expectClockStatus(t, w.recorder(t), recording.ClockStatus{StartAt: at, Reason: c.want})
			})
		})
	}
}

// Somebody stopped the clock, and later writes the time of the old start again. In the
// same pod that does nothing, and gives no reason.
func TestAnotherPodKnowsThatSomebodyStoppedTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		at := w.recorder(t).Spec.Clock.StartAt
		w.setClock(func(clock object) { delete(clock, "startAt"); clock["stopImmediately"] = true })
		w.recorders.conductor.ends()
		w.wait(second)
		w.replaceConductor(t, 0)
		w.setClock(func(clock object) { clock["startAt"] = at })
		w.wait(second)
		if got := w.recorders.conductor.commands(); len(got) != 0 {
			t.Errorf("the conductor in the second pod got %q, want nothing", got)
		}
		if held := w.recorder(t).Status.Clock; held == nil || held.Running || held.Reason != "" {
			t.Errorf("status.clock is %+v, want a clock that is stopped without a reason", held)
		}
	})
}

// The clock may go on while the program beside the conductor can't hear it. The operator
// says that it doesn't know, and not that the clock stopped.
func TestAClockThatNobodyHearsAnyMoreHasNoStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.conduct(t, startsAt(0))
		if held := w.recorder(t).Status.Clock; held == nil || !held.Running {
			t.Fatalf("status.clock is %+v, want that the clock runs", held)
		}
		w.recorders.conductor.change(func() { w.recorders.conductor.down = true })
		w.wait(2 * second)
		if held := w.recorder(t).Status.Clock; held != nil {
			t.Errorf("status.clock is %+v, want none", held)
		}
	})
}
