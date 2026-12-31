package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func (w *world) expectClock(t *testing.T, node string, status conditions.Status, reason string, words ...string) {
	t.Helper()
	clock := w.clock(t)
	got, _ := conditions.Find(clock.Conditions, conditionReady)
	if clock.Node != node || got.Status != status || got.Reason != reason {
		t.Errorf("the clock is on %q, and Ready is %q with the reason %q, want %q and %s with %s. The message is %q", clock.Node, got.Status, got.Reason, node, status, reason, got.Message)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
}

func (w *world) addMachine(name, router string) {
	node := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}}
	if router != "" {
		node.Labels = map[string]string{routerLabel: router}
	}
	w.api.put(nodesPath, name, node)
}

func TestTheMachineOfAClock(t *testing.T) {
	cases := []struct {
		name     string
		nodeName string
		machines map[string]string // the label of each one
		node     string
		reason   string
		word     string
	}{
		{"the only one", "", map[string]string{stage: "present", booth: "absent"}, stage, reasonStarting, bandPort},
		{"the chosen one", booth, map[string]string{stage: "present", booth: "present"}, booth, reasonStarting, ""},
		{"several", "", map[string]string{stage: "present", booth: "present"}, "", reasonSeveralMachines, "booth, stage"},
		{"none", "", map[string]string{stage: "absent", booth: ""}, "", reasonNoRouter, ""},
		{"an unknown name", "attic", map[string]string{stage: "present"}, "", reasonNodeNotFound, `"attic"`},
		{"a chosen one with no router", booth, map[string]string{stage: "present", booth: "absent"}, "", reasonNoRouter, booth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				for name, label := range c.machines {
					w.addMachine(name, label)
				}
				w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: c.nodeName}})
				w.startMatcher(t)
				settle()
				w.expectClock(t, c.node, conditions.False, c.reason, c.word)
			})
		})
	}
}

// A second machine must not part a clock from the pods that follow it.
func TestAClockKeepsItsMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.expectClock(t, stage, conditions.True, reasonClockPublished)
		w.addMachine(booth, "present")
		settle()
		w.expectClock(t, stage, conditions.True, reasonClockPublished)
		w.setReady(stage, false)
		settle()
		w.expectClock(t, stage, conditions.False, reasonNodeNotReady)
		w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: booth}})
		settle()
		w.expectClock(t, booth, conditions.False, reasonStarting)
	})
}

func (w *world) setInternal(beat *internalClock) {
	w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{Internal: beat}})
	settle()
}

// The operator's own sender claims the clock as any other program does,
// and exists only while the clock is to run.
func TestTheOperatorSendsAnInternalClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sender = "midi-clock-band"
		w := cast(t, nil)
		beat := internalClock{QuarterNotesPerMinute: 96.5, meter: meter{6, 8}}
		w.setInternal(&beat)
		w.expectClock(t, stage, conditions.True, reasonClockPublished)
		if slices.Contains(w.api.names(podsIn), sender) {
			t.Error("a pod sends a clock that isn't to run")
		}
		beat.Running = true
		w.setInternal(&beat)
		w.expectClock(t, stage, conditions.False, reasonStarting)
		pod := w.pod(t, sender)
		if pod.Spec.Containers[0].Image != "midi-operator:1" || pod.Spec.PriorityClassName != programPriority {
			t.Errorf("the pod is %+v, want the operator's image and the low priority", pod.Spec)
		}
		expectSame(t, "the program", pod.Spec.Containers[0].Command, []string{"/send-clock"})
		expectSame(t, "the arguments", pod.Spec.Containers[0].Args, []string{"96.5", "6", "8"})
		environment := w.mustPrepare(t, w.schedule(t, sender))
		w.setPodStatus(sender, runs(0, up, ""))
		if !slices.Contains(environment, "MIDI_DEVICE_CLOCK=/dev/snd/midiC7D0") {
			t.Errorf("the environment is %q, want the clock's cable", environment)
		}
		w.expectClock(t, stage, conditions.True, reasonClockPublished)

		beat.Beats = 4
		w.setInternal(&beat)
		if next := w.pod(t, sender); next.UID == pod.UID {
			t.Error("a new meter kept the pod")
		}
		w.setInternal(nil)
		if slices.Contains(w.api.names(podsIn), sender) || slices.Contains(w.api.names(claimsPath), sender) {
			t.Error("the pod or the claim is still there")
		}
	})
}
