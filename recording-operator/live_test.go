package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const listenerKey = practiceKey + "-listener"

func showing(levels, notes bool) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Live = &recording.Live{Levels: levels, Notes: notes} }
}

// offerLive creates a Recorder with a live view, and runs the operator.
func (w *world) offerLive(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.allowLive()
	w.offerScreen(t, append([]func(*recording.Recorder){showing(true, true)}, changes...)...)
}

// allowLive has the ClusterRoleBinding of the operator's manifests.
func (w *world) allowLive() {
	w.api.put(liveAccessKind, clusterRoleBinding{ClusterRoleBinding: rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: liveRole}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: liveRole},
	}})
}

// startListenerPod creates the pod that the Deployment controller would.
func (w *world) startListenerPod(t *testing.T) {
	t.Helper()
	template := stored[deployment](t, w.api, deploymentsKind, listenerKey).Spec.Template
	w.api.put(podsKind, object{
		"metadata": object{"name": recorderName + "-listener-0", "namespace": namespace, "labels": template.Labels},
		"spec":     clone(template.Spec), "status": running("192.0.2.40"),
	})
	w.wait(second)
}

func expectLive(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionLiveReady, status, reason, words...)
}

// listenerClaims returns the claims that the listener has.
func (w *world) listenerClaims(t *testing.T) []resourceClaim {
	t.Helper()
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	var claims []resourceClaim
	for _, each := range w.api.objects[claimsKind] {
		if held := convert[resourceClaim](t, each); held.Labels[labelComponent] == componentListener {
			claims = append(claims, held)
		}
	}
	return claims
}

func TestTheListenerReadsTheKeyboards(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.offerLive(t)
		claims := w.listenerClaims(t)
		if len(claims) != 1 || len(claims[0].Spec.Devices.Requests) != 1 || claims[0].Spec.Devices.Requests[0].Name != "keys" {
			t.Fatalf("the listener has the claims %+v, want one for keys", claims)
		}
		pod := stored[deployment](t, w.api, deploymentsKind, listenerKey).Spec.Template.Spec
		container := pod.Containers[0]
		if container.Image != testImage || !slices.Equal(container.Args, []string{"listen"}) || container.Env[0] != (corev1.EnvVar{Name: "LISTEN_PORTS", Value: "keys=MIDI_DEVICE_KEYS"}) {
			t.Errorf("the container runs %s %q with %v", container.Image, container.Args, container.Env)
		}
		if *pod.SecurityContext.RunAsUser != 1000 || *pod.AutomountServiceAccountToken || len(pod.Volumes) != 0 || !*container.SecurityContext.ReadOnlyRootFilesystem || container.SecurityContext.Capabilities.Drop[0] != "ALL" {
			t.Errorf("the pod isn't confined: %+v", pod)
		}
		expectLive(t, w.recorder(t), conditions.False, reasonListenerStarting)
		w.startListenerPod(t)
		r := w.recorder(t)
		expectLive(t, r, conditions.True, reasonLiveReady)
		if r.Status.ListenerAddress != addressOf(listenerKey+"-0")+":8080" {
			t.Errorf("the address of the listener is %q, want the one of its pod", r.Status.ListenerAddress)
		}
		expectNothingPruned(t, clone(r))
		subjects := stored[clusterRoleBinding](t, w.api, liveAccessKind, liveRole).Subjects
		if len(subjects) != 1 || subjects[0].Name != recorderName+"-screen" || subjects[0].Namespace != namespace {
			t.Errorf("the binding has the subjects %+v, want the account of the screen", subjects)
		}

		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "live") })
		w.wait(second)
		r = w.recorder(t)
		if _, found := conditions.Find(r.Status.Conditions, conditionLiveReady); found || r.Status.ListenerAddress != "" {
			t.Errorf("the status is %+v, want nothing about a live view", r.Status)
		}
		if left := w.listenerClaims(t); len(left) != 0 || w.api.exists(deploymentsKind, listenerKey) {
			t.Errorf("the listener or its claims %v are still there", left)
		}
		if left := stored[clusterRoleBinding](t, w.api, liveAccessKind, liveRole).Subjects; len(left) != 0 {
			t.Errorf("the binding still has the subjects %+v", left)
		}
	})
}

// movedKeys gives the port keys another device that its selector matches too, as after
// somebody put another keyboard in the place of the first one while the machine was off.
func movedKeys(s *studio.Studio) {
	for index := range s.Status.Instruments[0].Ports {
		if held := &s.Status.Instruments[0].Ports[index]; held.Name == "keys" {
			held.MidiPort = "node-1-other-keys"
		}
	}
}

// A claim keeps the device that it got, also when the device is gone. So the listener would
// wait for the old keyboard for good.
func TestAnotherKeyboardWithTheSameSelectorIsHeard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.offerLive(t)
		w.startListenerPod(t)
		before := w.listenerClaims(t)[0].Name
		w.api.put(studiosKind, practiceRoom(withSynth, movedKeys))
		w.wait(second)
		after := w.listenerClaims(t)
		if len(after) != 1 || after[0].Name == before {
			t.Errorf("the listener has the claims %+v, want one that isn't %s", after, before)
		}
		if mounted := *stored[deployment](t, w.api, deploymentsKind, listenerKey).Spec.Template.Spec.ResourceClaims[0].ResourceClaimName; mounted == before {
			t.Errorf("the pod still has the claim %s, whose device is the old keyboard", before)
		}
	})
}

// The access reaches every Synthesizer and Mixer of the cluster, so an account
// that somebody else made under the screen's name must not have it.
func TestOnlyTheScreensOwnAccountGetsTheLiveAccess(t *testing.T) {
	t.Parallel()
	subjects := func(w *world) []rbacv1.Subject {
		return stored[clusterRoleBinding](t, w.api, liveAccessKind, liveRole).Subjects
	}
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(accountsKind, object{"metadata": object{"name": recorderName + "-screen", "namespace": namespace}})
		w.offerLive(t, showing(true, false))
		expectScreen(t, w.recorder(t), conditions.False, reasonNameTaken)
		if got := subjects(w); len(got) != 0 {
			t.Errorf("the binding has the subjects %+v, want none for somebody else's account", got)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerLive(t, showing(true, false))
		if got := subjects(w); len(got) != 1 {
			t.Fatalf("the binding has the subjects %+v, want the screen's own account", got)
		}
		w.api.edit(accountsKind, practiceKey+"-screen", func(a object) {
			a["metadata"].(object)["ownerReferences"].([]any)[0].(object)["uid"] = "the-one-before"
		})
		w.wait(second)
		if got := subjects(w); len(got) != 0 {
			t.Errorf("the binding has the subjects %+v, want none for the account of an earlier Recorder", got)
		}
	})
}

func TestLiveReady(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		before  func(*world)
		change  func(*recording.Recorder)
		reason  string
		words   string
		listens bool
	}{
		{"the keyboard is unplugged", func(w *world) { w.addSynth(without("keys")) }, showing(true, true), reasonNoPorts, "InstrumentsReady", false},
		{"no instruments", func(*world) {}, showing(false, true), reasonNoPorts, "InstrumentsReady", false},
		{"only levels", func(w *world) { w.addSynth() }, showing(true, false), reasonLiveReady, "", false},
		{"no virtual cable or another fault of the claim", func(w *world) {
			w.addSynth(func(s *studio.Studio) {
				s.Status.Instruments[0].Ports = append(s.Status.Instruments[0].Ports, studio.InstrumentPort{Name: "pads", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: "pads"})
			})
		}, showing(true, true), reasonListenerStarting, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w)
				w.offerLive(t, c.change)
				status := conditions.False
				if c.reason == reasonLiveReady {
					status = conditions.True
				}
				expectLive(t, w.recorder(t), status, c.reason, c.words)
				if got := w.api.exists(deploymentsKind, listenerKey); got != c.listens {
					t.Errorf("the listener's Deployment exists: %v, want %v", got, c.listens)
				}
			})
		})
	}
}

// A keyboard that comes back gets the listener back, without a visit of a
// person.
func TestTheListenerFollowsTheKeyboard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(without("keys"))
		w.offerLive(t)
		w.addSynth()
		w.wait(second)
		if len(w.listenerClaims(t)) != 1 {
			t.Error("the listener has no claim after the keyboard came")
		}
		w.addSynth(without("keys"))
		w.wait(second)
		if len(w.listenerClaims(t)) != 0 || w.api.exists(deploymentsKind, listenerKey) {
			t.Error("the listener is still there after the keyboard left")
		}
	})
}

// Somebody who updates only the image has the old manifests.
func TestAnOperatorWithoutTheNewAccessStillRecords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.api.forbidden[liveAccessKind], w.api.forbidden[synthesizersKind] = true, true
		w.offerScreen(t, showing(true, false))
		expectLive(t, w.recorder(t), conditions.False, reasonAccessMissing, liveRole)
		w.api.put(recordingsKind, tuesdayPractice())
		w.wait(second)
		w.say(lineCapturing)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

// Two instruments that one keyboard plays share its cable.
func TestTwoInstrumentsShareAPort(t *testing.T) {
	t.Parallel()
	keys := func(node string) studio.InstrumentPort {
		return studio.InstrumentPort{Name: "keys", Role: studio.RolePlayedFrom, Class: "midi-port", Selector: "a", MidiPort: "port", Node: node}
	}
	pads := studio.InstrumentPort{Name: "keys", Role: studio.RolePlayedFrom, Class: "midi-port", Selector: "b", MidiPort: "port", Node: "node-2"}
	here, away := claimable(heardPorts([]studio.InstrumentStatus{
		{Name: "synth", Ports: []studio.InstrumentPort{keys("node-1")}},
		{Name: "organ", Ports: []studio.InstrumentPort{keys("node-1"), pads}},
	}), "")
	if len(here) != 1 || here[0].request != "keys" || strings.Join(here[0].plays, " ") != "synth organ" {
		t.Errorf("the listener claims %+v, want one port for both", here)
	}
	if !slices.Equal(away, []string{"keys2"}) {
		t.Errorf("the ports %q are away, want the one on the other machine", away)
	}
}
