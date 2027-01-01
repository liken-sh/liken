package main

// A Sequencer from its manifest to the sound: the matcher, the node, and
// a scheduler and a kubelet that the tests play.

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/dynamic-resource-allocation/cel"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/midi-operator/roland"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// cast returns a machine with two cards of cables, the MidiClock band, the
// Synthesizer rack, and the Sequencer drums, with both parts of the
// operator running. No program runs yet.
func cast(t *testing.T, change func(*world, *sequencerObject)) *world {
	t.Helper()
	w := newWorld(t)
	w.router.addCables(t, 5, 4)
	w.router.addCables(t, 7, 4)
	w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
	w.declareRack(nil)
	s := sequencerObject{
		Metadata: metadata{Name: "drums", Namespace: "studio"},
		Spec:     sequencerSpec{Image: "drums:1", Clock: "band", Plays: plays{Synthesizer: rack, Channel: 10}},
	}
	if change != nil {
		change(w, &s)
	}
	w.api.put(sequencersIn, "drums", s)
	w.startMatcher(t)
	w.startNode(t, stage, w.router)
	settle()
	return w
}

func (w *world) sequencer(t *testing.T) sequencerObject {
	t.Helper()
	return stored[sequencerObject](t, w.api, sequencersIn, "drums")
}

func (w *world) respec(t *testing.T, change func(*sequencerSpec)) {
	t.Helper()
	next := w.sequencer(t)
	change(&next.Spec)
	w.api.put(sequencersIn, "drums", next)
	settle()
}

func (w *world) pod(t *testing.T, name string) corev1.Pod {
	t.Helper()
	return stored[corev1.Pod](t, w.api, podsIn, name)
}

func (w *world) expectReady(t *testing.T, status conditions.Status, reason string, words ...string) {
	t.Helper()
	got, _ := conditions.Find(w.sequencer(t).Status.Conditions, conditionReady)
	if got.Status != status || got.Reason != reason {
		t.Errorf("Ready is %q with the reason %q, want %s with %s. The message is %q", got.Status, got.Reason, status, reason, got.Message)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
}

// schedule gives a pod's claim the devices that its selectors match, as
// the scheduler does.
func (w *world) schedule(t *testing.T, name string) *drav1.Claim {
	t.Helper()
	claim := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, name)
	var results []any
	for _, request := range claim.Spec.Devices.Requests {
		compiled := newSelectors().compile(request.Exactly.Selectors[0].CEL.Expression)
		var matches []string
		for _, device := range w.devices(t) {
			if matched, _, err := compiled.DeviceMatches(t.Context(), cel.Device{Driver: domain, Attributes: device.Attributes}); err == nil && matched {
				matches = append(matches, device.Name)
			}
		}
		if len(matches) != 1 {
			t.Fatalf("the request %s matches %q, want one device", request.Name, matches)
		}
		results = append(results, map[string]any{"request": request.Name, "driver": domain, "pool": stage, "device": matches[0]})
	}
	w.edit(claimsPath, name, func(object map[string]any) {
		object["status"] = map[string]any{"allocation": map[string]any{"devices": map[string]any{"results": results}}}
	})
	return &drav1.Claim{Namespace: "studio", Name: name, Uid: string(claim.UID)}
}

func (w *world) setPodStatus(name string, status corev1.PodStatus) {
	w.edit(podsIn, name, func(object map[string]any) { object["status"] = clone(status) })
	settle()
}

func runs(restarts int32, state corev1.ContainerState, patterns string) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodRunning,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: patternsContainer, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: patterns}},
		}},
		ContainerStatuses: []corev1.ContainerStatus{{Name: programContainer, RestartCount: restarts, State: state}},
	}
}

var (
	up      = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	crashed = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 2}}
)

// runPod does what the scheduler and the kubelet do for a pod.
func (w *world) runPod(t *testing.T, name string, patterns ...pattern) *drav1.Claim {
	t.Helper()
	claim := w.schedule(t, name)
	w.mustPrepare(t, claim)
	w.setPodStatus(name, runs(0, up, packed(patterns...)))
	return claim
}

func TestASequencerFromItsManifestToTheSound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.expectReady(t, conditions.False, reasonStarting)
		w.runPod(t, "drums", pattern{Name: "rock", Program: 1, meter: meter{4, 4}})
		w.expectReady(t, conditions.True, reasonCablesConnected, "band", synthPort, "channel 10")
		w.expectConnected(t, drumsToSynth)
		status := w.sequencer(t).Status
		if status.Node != stage || status.Port != drumsPort || status.Destination != synthPort || status.Restarts != 0 || len(status.Patterns) != 1 || status.Patterns[0].Name != "rock" {
			t.Errorf("the status is %+v", status)
		}
		e := w.startEngine(t)
		w.expectConnected(t, drumsToSynth, "45:0 44:0")
		e.play(2)

		writes := w.api.writeCount()
		w.startMatcher(t)
		settle()
		if got := w.api.writeCount() - writes; got > 1 { // the clock fell silent
			t.Errorf("a second matcher wrote %d times, want none", got)
		}
	})
}

// The program is somebody else's image. It gets a cable and nothing else.
func TestTheProgramsPodHasNoPrivileges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		pod := w.pod(t, "drums")
		program, reader := pod.Spec.Containers[0], pod.Spec.InitContainers[0]
		if *pod.Spec.AutomountServiceAccountToken || pod.Spec.PriorityClassName != programPriority || pod.Spec.RestartPolicy != corev1.RestartPolicyAlways {
			t.Errorf("the pod's spec is %+v, want no token, the low priority, and restarts", pod.Spec)
		}
		for _, each := range []corev1.Container{program, reader} {
			if *each.SecurityContext.AllowPrivilegeEscalation || len(each.SecurityContext.Capabilities.Drop) != 1 {
				t.Errorf("the container %s has the security context %+v", each.Name, each.SecurityContext)
			}
		}
		if program.Image != "drums:1" || reader.Image != "midi-operator:1" || pod.Spec.Volumes[0].Image.Reference != "drums:1" {
			t.Errorf("the images are %s, %s, and %s", program.Image, reader.Image, pod.Spec.Volumes[0].Image.Reference)
		}
		if len(program.Env) != 1 || program.Env[0].Name != "MIDI_CHANNEL_OUT" || program.Env[0].Value != "10" {
			t.Errorf("the environment is %+v, want the channel", program.Env)
		}
		expectSame(t, "the cable's variables", w.mustPrepare(t, w.schedule(t, "drums")), []string{
			"MIDI_DEVICE_CLOCK=/dev/snd/midiC7D0", "MIDI_DEVICE_CLOCK_1=/dev/snd/midiC7D0",
			"MIDI_DEVICE_OUT=/dev/snd/midiC7D0", "MIDI_DEVICE_OUT_1=/dev/snd/midiC7D0",
		})
	})
}

// Late ticks of a sender are late for everybody. The kernel shares a busy
// processor by this request.
func TestAProgramHasItsShareOfABusyMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.setInternal(&internalClock{QuarterNotesPerMinute: 96, meter: meter{4, 4}, Running: true})
		for _, name := range []string{"drums", "midi-clock-band"} {
			if got := w.pod(t, name).Spec.Containers[0].Resources.Requests.Cpu().MilliValue(); got < 100 {
				t.Errorf("the program of %s requests %dm of CPU, want at least 100m", name, got)
			}
		}
	})
}

// The operator and the image of a Sequencer change at the same time, and the
// last operator makes the pod. The next one replaces it only before it plays.
func TestAnUpgradeReplacesAProgramOnlyBeforeItStarts(t *testing.T) {
	list := packed(pattern{Name: "rock", Program: 1})
	starting := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}
	unread := func(program corev1.ContainerStatus) corev1.PodStatus {
		program.Name = programContainer
		return corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{program},
			InitContainerStatuses: []corev1.ContainerStatus{{Name: patternsContainer, State: starting}}}
	}
	cases := []struct {
		name   string
		status corev1.PodStatus
		reader string
	}{
		{"it has no status", corev1.PodStatus{}, "midi-operator:2"},
		{"it still reads the list", unread(corev1.ContainerStatus{State: starting}), "midi-operator:2"},
		{"it has read the list", runs(0, starting, list), "midi-operator:1"},
		{"it plays", runs(0, up, list), "midi-operator:1"},
		{"it plays, and nobody knows of the list", unread(corev1.ContainerStatus{State: up}), "midi-operator:1"},
		{"it played", unread(corev1.ContainerStatus{RestartCount: 1, State: starting}), "midi-operator:1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.router.addCables(t, 5, 4)
				w.router.addCables(t, 7, 4)
				w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
				w.declareRack(nil)
				w.api.put(sequencersIn, "drums", sequencerObject{
					Metadata: metadata{Name: "drums", Namespace: "studio"},
					Spec:     sequencerSpec{Image: "drums:2", Clock: "band", Plays: plays{Synthesizer: rack, Channel: 10}},
				})
				w.startNode(t, stage, w.router)
				stop := w.startMatcher(t)
				settle()
				w.setPodStatus("drums", c.status)
				stop()
				own := w.pod(t, "midi-operator-0")
				own.Spec.Containers[0].Image = "midi-operator:2"
				w.api.put(podsIn, "midi-operator-0", own)
				w.startMatcher(t)
				settle()
				next := w.pod(t, "drums")
				if got := next.Spec.InitContainers[0].Image; got != c.reader {
					t.Errorf("%s reads the list, want %s", got, c.reader)
				}
				time.Sleep(time.Minute)
				if w.pod(t, "drums").UID != next.UID {
					t.Error("the pod was replaced again")
				}
			})
		})
	}
}

// mirror is the API server of a cluster whose admission webhook writes the
// name of a registry mirror into the images of each new pod. It counts them.
type mirror struct {
	next http.Handler
	pods atomic.Int32
}

func (m *mirror) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == podsIn {
		m.pods.Add(1)
		sent, _ := io.ReadAll(r.Body)
		stored := bytes.ReplaceAll(sent, []byte(`"image":"`), []byte(`"image":"mirror.example/`))
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(stored)), int64(len(stored))
	}
	m.next.ServeHTTP(w, r)
}

// The image in the pod never has the name that the operator asked for, and
// the program has to start all the same.
func TestAWebhookThatRewritesImagesReplacesNoPodAgain(t *testing.T) {
	cases := []struct {
		name     string
		operator string // The image of the operator that starts next.
		wrote    bool   // Whether the last operator wrote the annotation.
		pods     int32
	}{
		{"the operator restarts", "midi-operator:1", true, 1},
		{"the operator has a new release", "midi-operator:2", true, 2},
		{"the last release wrote no annotation", "midi-operator:2", false, 2},
		{"the same image, and no annotation", "midi-operator:1", false, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				api := &mirror{next: w.api.recorded.Around(w.api)}
				w.api.server = apiservertest.Start(t, api)
				w.router.addCables(t, 5, 4)
				w.router.addCables(t, 7, 4)
				w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
				w.declareRack(nil)
				w.api.put(sequencersIn, "drums", drums())
				w.startNode(t, stage, w.router)
				stop := w.startMatcher(t)
				time.Sleep(time.Minute)
				if got := api.pods.Load(); got != 1 {
					t.Fatalf("the first operator made %d pods in a minute, want 1", got)
				}
				stop()
				if made := w.pod(t, "drums"); !c.wrote {
					delete(made.Annotations, readerAnnotation)
					w.api.put(podsIn, "drums", made)
				}
				own := w.pod(t, "midi-operator-0")
				own.Spec.Containers[0].Image = c.operator
				w.api.put(podsIn, "midi-operator-0", own)
				w.startMatcher(t)
				time.Sleep(time.Minute)
				if got := api.pods.Load(); got != c.pods {
					t.Errorf("both operators made %d pods, want %d", got, c.pods)
				}
			})
		})
	}
}

// The mute waits for the bar, and Ready doesn't claim it before.
func TestReadySaysWhenAMuteIsHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		e := w.startEngine(t)
		e.play(1)
		expect := func(words string) {
			t.Helper()
			e.sendTicks(48) // The matcher waits for half a second of quiet.
			w.expectReady(t, conditions.True, reasonCablesConnected, words)
		}
		w.setMutedWithin(t, true)
		expect("muted from the next bar on")
		e.play(1)
		expect("no instrument gets its notes")
		w.setMutedWithin(t, false)
		expect("muted until the next bar")
	})
}

func TestWhatASequencerWaitsFor(t *testing.T) {
	cases := []struct {
		name   string
		change func(*world, *sequencerObject)
		reason string
		word   string
	}{
		{"no clock", func(_ *world, s *sequencerObject) { s.Spec.Clock = "choir" }, reasonClockNotFound, `"choir"`},
		{"a clock with no machine", func(w *world, _ *sequencerObject) {
			w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: "attic"}})
		}, reasonClockNotReady, `"attic"`},
		{"no synthesizer", func(_ *world, s *sequencerObject) { s.Spec.Plays.Synthesizer = "organ" }, reasonSynthesizerNotFound, `"organ"`},
		{"a synthesizer that is unplugged", func(w *world, _ *sequencerObject) {
			w.api.put(synthesizersPath, rack, synthesizerObject{Metadata: metadata{Name: rack}, Spec: synthesizerSpec{MidiIn: connectionEnd{"false"}}})
		}, reasonNoMatch, "no port"},
		{"a selector that matches nothing", func(_ *world, s *sequencerObject) { s.Spec.Plays = plays{Selector: "false", Channel: 1} }, reasonNoMatch, "spec.plays.selector"},
		{"an instrument on another machine", func(w *world, s *sequencerObject) {
			w.setReady(booth, true)
			w.api.put(portsPath, "booth-synth", port("booth-synth", booth, midiPortStatus{Direction: destination, Port: 1, Vendor: "0582"}))
			w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: stage}})
			s.Spec.Plays = plays{Selector: `device.attributes["midi.liken.sh"].vendor == "0582"`, Channel: 1}
		}, reasonDifferentMachines, booth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, c.change)
				w.expectReady(t, conditions.False, c.reason, c.word)
				expectSame(t, "the pods", w.api.names(podsIn), []string{"midi-operator-0"})
				if status := w.sequencer(t).Status; status.Node != "" || status.Port != "" {
					t.Errorf("the status is %+v, want no machine", status)
				}
			})
		})
	}
}

// What the pod's status says becomes the reason, so that nobody has to
// look for the pod first.
func TestWhyAProgramDoesNotPlay(t *testing.T) {
	waiting := func(reason string) corev1.ContainerState {
		return corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: "back-off"}}
	}
	cases := []struct {
		name     string
		status   corev1.PodStatus
		reason   string
		restarts int
	}{
		{"no machine", corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{
			{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "0/1 nodes are available."},
		}}, reasonPodRefused, 0},
		{"no image", runs(0, waiting("ImagePullBackOff"), ""), reasonImagePullFailed, 0},
		{"a bad container", runs(0, waiting("CreateContainerError"), ""), reasonPodRefused, 0},
		{"creating", runs(0, waiting("ContainerCreating"), ""), reasonStarting, 0},
		{"an exit", runs(0, crashed, ""), reasonContainerRestarting, 1},
		{"a wait after an exit", runs(3, waiting("CrashLoopBackOff"), ""), reasonContainerRestarting, 4},
		{"no image after an exit", corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{
			{Name: programContainer, RestartCount: 3, State: waiting("ImagePullBackOff"), LastTerminationState: crashed},
		}}, reasonImagePullFailed, 4},
		{"a list that nothing reads", corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{{
			Name: patternsContainer, RestartCount: 7, State: waiting("CrashLoopBackOff"),
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}},
		}}, ContainerStatuses: []corev1.ContainerStatus{{Name: programContainer, State: waiting("PodInitializing")}}}, reasonContainerRestarting, 0},
		{"the kubelet ended it", corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Message: "The node was low on resource: memory."}, reasonPodRefused, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, nil)
				w.setPodStatus("drums", c.status)
				w.expectReady(t, conditions.False, c.reason)
				if got := w.sequencer(t).Status.Restarts; got != c.restarts {
					t.Errorf("status.restarts is %d, want %d", got, c.restarts)
				}
			})
		})
	}
}

func TestAProgramWaitsForACableOfTheSecondCard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(w *world, _ *sequencerObject) { w.router.removeCables(t, 7) })
		w.expectReady(t, conditions.False, reasonNoFreeCable, "second card", "snd_virmidi.enable")
		w.router.addCables(t, 9, 4)
		settle()
		w.expectReady(t, conditions.False, reasonStarting)
		w.runPod(t, "drums")
		w.expectReady(t, conditions.True, reasonCablesConnected)
	})
}

// Somebody's database has the name of the Sequencer.
func TestAnObjectOfSomebodyElseStays(t *testing.T) {
	for kind, collection := range map[string]string{"Pod": podsIn, "ResourceClaim": claimsPath} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				theirs := map[string]any{"metadata": map[string]any{"name": "drums", "namespace": "studio", "labels": map[string]any{"app": "database"}}}
				w := cast(t, func(w *world, _ *sequencerObject) { w.api.put(collection, "drums", theirs) })
				w.expectReady(t, conditions.False, reasonNameTaken, kind)
				uid := meta(stored[map[string]any](t, w.api, collection, "drums"))["uid"]
				w.respec(t, func(s *sequencerSpec) { s.Image = "drums:2" })
				w.respec(t, func(s *sequencerSpec) { s.Clock = "none" })
				if got := meta(stored[map[string]any](t, w.api, collection, "drums"))["uid"]; got != uid {
					t.Errorf("the %s is %v, want the one of somebody else, %v", kind, got, uid)
				}
				w.respec(t, func(s *sequencerSpec) { s.Clock = "band" })
				time.Sleep(3 * matcherRetry)
				w.api.remove(collection, "drums")
				time.Sleep(matcherRetry)
				settle()
				w.expectReady(t, conditions.False, reasonStarting)
			})
		})
	}
}

// An object with the matcher's label and another owner isn't its own
// either.
func TestAPodOfAnEarlierSequencerStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		earlier := ownerOf(sequencerKind, metadata{Name: "drums", UID: "earlier"})
		w := cast(t, func(w *world, _ *sequencerObject) {
			w.api.put(podsIn, "drums", corev1.Pod{ObjectMeta: metav1.ObjectMeta{
				Name: "drums", Namespace: "studio", Labels: map[string]string{managedByLabel: component}, OwnerReferences: []metav1.OwnerReference{earlier},
			}})
		})
		w.expectReady(t, conditions.False, reasonNameTaken)
		if got := w.pod(t, "drums").OwnerReferences[0].UID; got != "earlier" {
			t.Errorf("the pod belongs to %s, want the earlier Sequencer", got)
		}
	})
}

func TestWhatAChangeOfTheSpecReplaces(t *testing.T) {
	cases := []struct {
		name       string
		change     func(*sequencerSpec)
		pod, claim bool
	}{
		{"pattern", func(s *sequencerSpec) { s.Pattern = "rock" }, false, false},
		{"form", func(s *sequencerSpec) { s.Form = "signpost" }, false, false},
		{"muted", func(s *sequencerSpec) { s.Muted = true }, false, false},
		{"image", func(s *sequencerSpec) { s.Image = "drums:2" }, true, false},
		{"channel", func(s *sequencerSpec) { s.Plays.Channel = 9 }, true, true},
		{"clock", func(s *sequencerSpec) { s.Clock = "choir" }, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, func(w *world, _ *sequencerObject) {
					w.api.put(clocksPath, "choir", midiClock{Metadata: metadata{Name: "choir"}})
				})
				w.runPod(t, "drums")
				pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
				w.respec(t, c.change)
				if got := w.pod(t, "drums").UID != pod; got != c.pod {
					t.Errorf("the pod was replaced: %t, want %t", got, c.pod)
				}
				if got := w.uidOf("drums") != claim; got != c.claim {
					t.Errorf("the claim was replaced: %t, want %t", got, c.claim)
				}
			})
		})
	}
}

// Somebody pulls the synthesizer's cable, and deletes the clock. The
// program plays on, and it's heard again when both are back.
func TestAProgramOutlivesWhatItNeeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		uid := w.pod(t, "drums").UID
		w.router.unplug(t, 2)
		settle()
		w.expectReady(t, conditions.False, reasonNoMatch)
		w.api.remove(clocksPath, "band")
		settle()
		w.expectReady(t, conditions.False, reasonClockNotFound)
		if status := w.sequencer(t).Status; status.Node != stage || status.Port != drumsPort {
			t.Errorf("the status is %+v, want the machine and the port", status)
		}
		w.router.plug(t, 2, "3-10", synthesizer)
		w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
		settle()
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectConnected(t, drumsToSynth)
		if got := w.pod(t, "drums").UID; got != uid {
			t.Error("the pod was replaced")
		}
		w.respec(t, func(s *sequencerSpec) { s.Clock = "none" })
		expectSame(t, "the pods", w.api.names(podsIn), []string{"midi-operator-0"})
		expectSame(t, "the claims", w.api.names(claimsPath), nil)
	})
}

// The notes of a program that crashed end, and only on its channel.
func TestACrashSilencesTheChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		w.router.take()
		w.setPodStatus("drums", runs(0, crashed, ""))
		w.expectDone(t, "silence 24:0 [10]")
		w.setPodStatus("drums", runs(1, up, ""))
		w.expectDone(t)
		w.expectReady(t, conditions.True, reasonCablesConnected)
	})
}

// The kubelet refuses one pod after another. Each one waits longer, and
// people get one Event.
func TestAPodThatTheKubeletEndsIsReplacedAfterAWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		refused := corev1.PodStatus{Phase: corev1.PodFailed, Reason: "OutOfcpu", Message: "Node didn't have enough resource: cpu."}
		first := w.pod(t, "drums").UID
		w.setPodStatus("drums", refused)
		w.expectReady(t, conditions.False, reasonPodRefused, "OutOfcpu")
		if w.pod(t, "drums").UID != first {
			t.Error("the pod was replaced at once")
		}
		time.Sleep(endedpods.Wait(0))
		settle()
		second := w.pod(t, "drums")
		if second.UID == first || second.Annotations[triesAnnotation] != "1" {
			t.Errorf("after the first wait, the pod is %s with %v, want the next one", second.UID, second.Annotations)
		}
		w.setPodStatus("drums", refused)
		next := second.CreationTimestamp.Add(endedpods.Wait(1))
		time.Sleep(time.Until(next))
		synctest.Wait()
		if w.pod(t, "drums").UID != second.UID {
			t.Error("the second wait was no longer than the first")
		}
		count := 0
		for _, event := range w.api.recorded.About(sequencerKind, "drums") {
			if event.Reason == reasonPodRefused {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%d Events say that the pod was refused, want one", count)
		}
		settle()
		if third := w.pod(t, "drums"); third.UID == second.UID || third.Annotations[triesAnnotation] != "2" {
			t.Errorf("after the second wait, the pod is %s with %v, want the next one", third.UID, third.Annotations)
		}
		w.runPod(t, "drums")
		w.expectReady(t, conditions.True, reasonCablesConnected)
	})
}

// The API server refuses the pod, as with a ResourceQuota.
func TestAPodThatTheAPIServerRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(w *world, _ *sequencerObject) { w.api.refuseCreate(podsIn, true) })
		w.expectReady(t, conditions.False, reasonPodRefused, "exceeded quota")
		w.api.refuseCreate(podsIn, false)
		time.Sleep(matcherRetry)
		settle()
		w.expectReady(t, conditions.False, reasonStarting)
	})
}

func TestAChannelThatNothingReceives(t *testing.T) {
	performance := func(channels ...int) synthesizerStatus {
		s := synthesizerStatus{Mode: "Performance"}
		for at, channel := range channels {
			s.Parts = append(s.Parts, roland.Part{Number: at + 1, Channel: channel})
		}
		return s
	}
	cases := []struct {
		name   string
		status synthesizerStatus
		reason string
		word   string
	}{
		{"a part on it", performance(1, 10), reasonCablesConnected, ""},
		{"parts on others", performance(1, 2), reasonChannelNotReceived, "the channels 1, 2"},
		{"Patch mode on another", synthesizerStatus{Mode: "Patch", Selection: &roland.Sound{Channel: 1}}, reasonChannelNotReceived, "Patch mode and receives channel 1"},
		{"nobody knows", synthesizerStatus{}, reasonCablesConnected, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, nil)
				w.runPod(t, "drums")
				next := w.rack(t)
				next.Mode, next.Selection, next.Parts = c.status.Mode, c.status.Selection, c.status.Parts
				conditions.Set(&next.Conditions, conditions.Condition{Type: conditionReachable, Status: conditions.True, Reason: reasonAnswered})
				w.edit(synthesizersPath, rack, func(object map[string]any) { object["status"] = clone(next) })
				settle()
				status := conditions.False
				if c.reason == reasonCablesConnected {
					status = conditions.True
				}
				w.expectReady(t, status, c.reason, c.word)
			})
		})
	}
}

func TestAPatternThatTheImageDoesNotPlay(t *testing.T) {
	rock, waltz, beats := pattern{Name: "rock", Program: 1, meter: meter{4, 4}}, pattern{Name: "waltz", Program: 2, meter: meter{3, 4}}, pattern{Name: "every-beat", Program: 3}
	cases := []struct {
		name     string
		selected string
		patterns []pattern
		clock    meter
		reason   string
		word     string
	}{
		{"none selected", "", nil, meter{4, 4}, reasonCablesConnected, ""},
		{"in the meter", "waltz", []pattern{rock, waltz}, meter{3, 4}, reasonCablesConnected, ""},
		{"in every meter", "every-beat", []pattern{beats}, meter{7, 8}, reasonCablesConnected, ""},
		{"a clock that never ran", "waltz", []pattern{rock, waltz}, meter{}, reasonCablesConnected, ""},
		{"no list", "rock", nil, meter{4, 4}, reasonPatternNotFound, "/sequencer.yaml"},
		{"another name", "polka", []pattern{rock, waltz}, meter{4, 4}, reasonPatternNotFound, "It has rock"},
		{"another meter", "waltz", []pattern{rock, waltz, beats}, meter{4, 4}, reasonMeterNotPlayed, "These fit: rock, every-beat"},
		{"nothing that fits", "waltz", []pattern{waltz}, meter{4, 4}, reasonMeterNotPlayed, "no pattern that fits"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, func(w *world, s *sequencerObject) {
					w.edit(clocksPath, "band", func(object map[string]any) { object["status"] = clone(midiClockStatus{Node: stage, meter: c.clock}) })
					s.Spec.Pattern = c.selected
				})
				w.runPod(t, "drums", c.patterns...)
				status := conditions.False
				if c.reason == reasonCablesConnected {
					status = conditions.True
				}
				w.expectReady(t, status, c.reason, c.word)
			})
		})
	}
}

// A MidiConnection from the port of a program says why it plays nothing.
func TestAConnectionFromAProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(w *world, _ *sequencerObject) {
			w.router.plug(t, 3, "3-4", eightJacks)
			jack := `device.attributes["midi.liken.sh"].vendor == "0763" && device.attributes["midi.liken.sh"].port == 1`
			w.declare("drums-to-jack", `device.attributes["midi.liken.sh"].sequencer == "drums"`, jack)
			w.declare("clock-to-jack", `device.attributes["midi.liken.sh"].clock == "band"`, jack)
		})
		w.expectCondition(t, "drums-to-jack", conditions.False, reasonSequencerNotRunning, "studio/drums")
		w.expectCondition(t, "clock-to-jack", conditions.False, reasonClockNotSent, `"band"`)
		w.runPod(t, "drums")
		w.startEngine(t)
		w.expectCondition(t, "drums-to-jack", conditions.True, reasonPortsConnected)
		w.expectCondition(t, "clock-to-jack", conditions.True, reasonPortsConnected)
		w.expectConnected(t, drumsToSynth, "44:0 28:0", "45:0 28:0", "45:0 44:0")
		w.respec(t, func(s *sequencerSpec) { s.Muted = true })
		w.expectCondition(t, "drums-to-jack", conditions.False, reasonMuted)
		w.expectReady(t, conditions.True, reasonCablesConnected, "muted")
		w.expectConnected(t, "45:0 28:0", "45:0 44:0")
	})
}

// A release that changes one of these replaces every program that plays
// when the operator is upgraded. So the hashes come from the spec and the
// names in it, and not from what we make of them.
func TestTheVersionsOfAProgramStayTheSameInEachRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		claim := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, "drums")
		expectSame(t, "the versions", []string{
			"pod " + w.pod(t, "drums").Annotations[specAnnotation], "claim " + claim.Annotations[specAnnotation], "wish " + claim.Annotations[wishAnnotation],
		}, []string{"pod 0409baec04c0bded", "claim 1a583aedbb42bd59", "wish 4ac65cbd5c6df9c6"})
	})
}

// The API server keeps a pod until its containers have ended, and a claim
// until its pod has.
func TestTheNextPodWaitsForTheEndOfTheLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		for _, collection := range []string{podsIn, claimsPath} {
			w.edit(collection, "drums", func(object map[string]any) { meta(object)["deletionTimestamp"] = "2026-12-29T12:00:00Z" })
		}
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		w.respec(t, func(s *sequencerSpec) { s.Image, s.Plays.Channel = "drums:2", 9 })
		w.expectReady(t, conditions.False, reasonStarting, "is ending")
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the matcher replaced a pod or a claim that hadn't ended")
		}
		w.api.remove(podsIn, "drums")
		settle()
		w.expectReady(t, conditions.False, reasonStarting, "is ending")
		w.api.remove(claimsPath, "drums")
		settle()
		if got := w.pod(t, "drums"); got.Spec.Containers[0].Image != "drums:2" || got.Spec.Containers[0].Env[0].Value != "9" {
			t.Errorf("the next pod runs %s on channel %s, want drums:2 on 9", got.Spec.Containers[0].Image, got.Spec.Containers[0].Env[0].Value)
		}
	})
}

func TestTheKernelRefusesToConnectAProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		w.router.unplug(t, 2)
		settle()
		w.router.setBusy(sequencer.Address{Client: clientOf(2)}, true)
		w.router.plug(t, 2, "3-10", synthesizer)
		settle()
		w.expectReady(t, conditions.False, reasonConnectFailed, synthPort, "in use")
	})
}
