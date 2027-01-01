package main

// Two releases and one claim. The release 2027.01.01-001 and the earlier ones
// put the port of an entry into the claim, and connect the program from the
// hold in the CDI file.

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// afterTheLastRelease returns the world of withBass as the release
// 2027.01.01-001 left it. Its pod plays, and the claim has the device of the
// keyboard. testdata has the objects and the CDI file that it wrote.
func afterTheLastRelease(t *testing.T) *world {
	t.Helper()
	body, err := os.ReadFile("testdata/bass-2027.01.01-001.json")
	must(t, err)
	var left struct {
		CDI                   json.RawMessage
		Claim, Pod, Sequencer map[string]any
	}
	must(t, json.Unmarshal(body, &left))
	w := newWorld(t)
	w.router.addCables(t, 5, 4)
	w.router.addCables(t, 7, 4)
	w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
	w.declareRack(nil)
	w.api.put(connectionsPath, "keys-to-synth", midiConnection{
		Metadata: metadata{Name: "keys-to-synth"}, Spec: midiConnectionSpec{From: connectionEnd{keysSelector}, To: connectionEnd{synthSelector}},
		Status: midiConnectionStatus{From: keysPort, To: synthPort, Node: stage},
	})
	w.api.mu.Lock()
	w.api.store(sequencersIn, "drums", left.Sequencer)
	w.api.store(claimsPath, "drums", left.Claim)
	w.api.store(podsIn, "drums", left.Pod)
	w.api.mu.Unlock()
	must(t, os.MkdirAll(w.router.cdi(), 0o755))
	must(t, os.WriteFile(cdiFile(w.router.cdi(), "uid-drums-25"), left.CDI, 0o644))
	for _, each := range [][2]int{{44, 24}, {20, 45}, {20, 24}} {
		w.router.join(sequencer.Address{Client: uint8(each[0])}, sequencer.Address{Client: uint8(each[1])})
	}
	return w
}

func TestAnUpgradeKeepsABassThatPlays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := afterTheLastRelease(t)
		w.startNode(t, stage, w.router)
		w.startMatcher(t)
		settle()
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		if pod != "uid-drums-28" || claim != "uid-drums-25" {
			t.Errorf("the pod is %s and the claim %s, want the ones of the last release", pod, claim)
		}
		w.expectConnected(t, keysToSynth, keysToBass, bassToSynth)
		w.expectDone(t)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound, keysPort)

		// The keyboard moves, and the slice still has the device of the claim.
		w.router.unplug(t, 1)
		w.router.plug(t, 3, "1-1", keyboard)
		settle()
		w.expectConnected(t, "28:0 24:0", "28:0 45:0", bassToSynth)
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the pod or the claim was replaced")
		}
		if got := w.offered(t); !slices.ContainsFunc(got, func(each string) bool { return strings.HasPrefix(each, keysDevice) }) {
			t.Errorf("the slice offers %q, want the device %s that the claim has", got, keysDevice)
		}
	})
}

// The machine started again, without the keyboard that the claim names. The
// program doesn't wait for it, and hears it later.
func TestAClaimOfTheLastReleaseStartsWithoutItsKeyboard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := afterTheLastRelease(t)
		must(t, os.Remove(cdiFile(w.router.cdi(), "uid-drums-25")))
		w.router.unplug(t, 1)
		w.startNode(t, stage, w.router)
		w.startMatcher(t)
		settle()
		w.mustPrepare(t, &drav1.Claim{Namespace: "studio", Name: "drums", Uid: "uid-drums-25"})
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectHearing(t, "drums", conditions.False, reasonNoMatch)
		w.expectConnected(t, bassToSynth)
		if got := w.offered(t); slices.ContainsFunc(got, func(each string) bool { return strings.HasPrefix(each, "hears-nothing") }) {
			t.Errorf("the slice offers %q, want only ports that exist", got)
		}
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		w.expectConnected(t, keysToSynth, keysToBass, bassToSynth)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound)
	})
}

// lastReleaseVersion is how the release 2027.01.01-001 makes the version of a
// claim. It replaces a claim that has another one.
func lastReleaseVersion(s sequencerObject) string {
	return digestOf([]any{s.Status.Node, s.Spec.Clock, s.Status.Destination, s.Spec.Plays.Channel, s.Spec.Hears, s.Status.Hears})
}

// After a rollback, the last release keeps the claim when its version fits the
// status. Then it connects each cable to the port in its hold, and must not
// find the clock there.
func TestARollbackFindsAClaimThatItKeeps(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, w *world)
		want   string
	}{
		{"the first keyboard", func(*testing.T, *world) {}, keysPort},
		{"the keyboard in another port", func(t *testing.T, w *world) {
			w.router.unplug(t, 1)
			w.router.plug(t, 3, "1-1", keyboard)
		}, "stage-usb-09e8-0049-1-1-port-1-source"},
		{"the keyboard is gone", func(t *testing.T, w *world) { w.router.unplug(t, 1) }, keysPort},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withBass(t, nil)
				w.runPod(t, "drums")
				c.change(t, w)
				settle()
				claim := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, "drums")
				if got, want := claim.Annotations[specAnnotation], lastReleaseVersion(w.sequencer(t)); got != want {
					t.Errorf("the version of the claim is %s, and the last release wants %s", got, want)
				}
				if got := w.heldPort(t, "chords"); got != c.want {
					t.Errorf("the last release connects the cable to %s, want %s", got, c.want)
				}
			})
		})
	}
}

// heldPort reads the port of a request as the last release does.
func (w *world) heldPort(t *testing.T, request string) string {
	t.Helper()
	holds, err := readHolds(w.router.cdi())
	must(t, err)
	held := holds[w.uidOf("drums")]
	at := slices.IndexFunc(held, func(h hold) bool { return h.Request == request })
	if at < 0 {
		t.Fatalf("the claim has no hold for %s", request)
	}
	return held[at].Port.Metadata.Name
}

// The last release would connect the clock to the cable, and the bass would
// take each tick for what its partner plays.
func TestARollbackFindsNoClockForAnEntryWithoutAPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(_ *world, s *sequencerSpec) { s.Hears[0].Selector = "false" })
		w.runPod(t, "drums")
		if got := w.heldPort(t, "chords"); got != "stage-hears-nothing" {
			t.Errorf("the hold has the port %s, want one that doesn't exist", got)
		}
		for _, each := range w.api.names(portsPath) {
			if each == "stage-hears-nothing" {
				t.Error("the name has a MidiPort")
			}
		}
	})
}

// A node's pod of the last release prepared the claim of a new matcher, and took
// the clock for what the program hears.
func TestTheClockLeavesACableThatTheLastReleaseConnected(t *testing.T) {
	cases := []struct {
		name, selector string
		unplugged      bool
		want           []string
	}{
		{"the entry has a port", keysSelector, false, []string{keysToSynth, keysToBass, bassToSynth, "46:0 44:0"}},
		{"the entry has none", "false", false, []string{keysToSynth, bassToSynth, "46:0 44:0"}},
		{"the keyboard of the entry is unplugged", keysSelector, true, []string{bassToSynth, "46:0 44:0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.router.addCables(t, 5, 4)
				w.router.addCables(t, 7, 4)
				w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
				w.declareRack(nil)
				w.declare("keys-to-synth", keysSelector, synthSelector)
				w.api.put(sequencersIn, "drums", sequencerObject{
					Metadata: metadata{Name: "drums", Namespace: "studio"},
					Spec: sequencerSpec{Image: "bass:1", Clock: "band", Plays: plays{Synthesizer: rack, Channel: 2},
						Hears: []hears{{Name: "chords", Selector: c.selector}}},
				})
				w.startMatcher(t)
				stop := w.startNode(t, stage, w.router)
				settle()
				claim := w.runPod(t, "drums")
				w.startEngine(t)
				if c.unplugged {
					w.router.unplug(t, 1)
					settle()
				}
				stop()
				holds, err := readHolds(w.router.cdi())
				must(t, err)
				held := holds[claim.Uid]
				held[2].Port, held[2].Allocated = held[0].Port, nil
				must(t, writeHolds(w.router.cdi(), claim.Uid, held))
				w.startNode(t, stage, w.router)
				settle()
				w.expectConnected(t, c.want...)
			})
		})
	}
}

// The matcher patches the claim, and then it can't write the status. The
// keyboard goes before the next try, so neither the status nor the keyboard
// says which ports the version of the claim has.
func TestAFailedStatusWriteReplacesNoProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(w *world, _ *sequencerSpec) { w.router.unplug(t, 1) })
		w.runPod(t, "drums")
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		w.refuseStatusIn(sequencersIn)
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		// The last release finds the same keyboard, and keeps the claim for it.
		chosen := w.sequencer(t)
		chosen.Status.Hears = []heardPort{{Name: "chords", Port: keysPort}}
		patched := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, "drums")
		if got, want := patched.Annotations[specAnnotation], lastReleaseVersion(chosen); got != want {
			t.Errorf("the version of the claim is %s, and the last release wants %s", got, want)
		}
		w.refuseStatusIn("")
		w.router.unplug(t, 1)
		settle()
		time.Sleep(time.Minute)
		settle()
		if !slices.Contains(w.api.names(podsIn), "drums") || w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the pod or the claim was replaced")
		}
	})
}

func (w *world) refuseStatusIn(collection string) {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	w.api.noStatusIn = collection
}

// Somebody else can delete the claim and create another one with its name after
// the matcher read it.
func TestAPatchIsOnlyForTheClaimThatTheMatcherRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		client := synthClient(w)
		m := newMatcher(client, nil, "midi-operator-0", "studio", w.report)
		err := m.claims.annotate(metav1.ObjectMeta{Namespace: "studio", Name: "drums", UID: "another"}, map[string]string{specAnnotation: "x"})
		if !errors.Is(err, apiclient.ErrConflict) {
			t.Errorf("the patch returned %v, want a conflict", err)
		}
		if got := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, "drums").Annotations[specAnnotation]; got == "x" {
			t.Error("the patch changed a claim with another UID")
		}
	})
}

// Somebody installs the new image with the ClusterRole of the last release.
// Without the verb patch, the program hears no other port, and plays on.
func TestAClaimThatCannotBePatchedStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		w.forbidPatch(true)
		w.router.unplug(t, 1)
		w.router.plug(t, 3, "1-1", keyboard)
		time.Sleep(time.Minute)
		settle()
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the pod or the claim was replaced")
		}
		w.forbidPatch(false)
		time.Sleep(time.Hour)
		settle()
		w.expectConnected(t, "28:0 24:0", "28:0 45:0", bassToSynth)
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the pod or the claim was replaced")
		}
	})
}

func (w *world) forbidPatch(forbidden bool) {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	w.api.noPatch = forbidden
}
