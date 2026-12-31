package main

// The pads of a keyboard: which ports the listener claims, and what PadsReady says.

import (
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const padChannel = 10

// padded is a Recorder whose pads have the usual keys.
func padded(r *recording.Recorder) {
	r.Spec.Pads = &recording.Pads{Port: "keys", Channel: padChannel}
}

func (w *world) requestsOfTheListener(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, claim := range w.listenerClaims(t) {
		for _, request := range claim.Spec.Devices.Requests {
			names = append(names, request.Name)
		}
	}
	return names
}

func expectPads(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionPadsReady, status, reason, words...)
}

// addPads gives the synthesizer a second keyboard. Its pads are on another machine
// when node isn't node-1.
func addPads(node string) func(*studio.Studio) {
	return func(s *studio.Studio) {
		s.Status.Instruments[0].Ports = append(s.Status.Instruments[0].Ports, studio.InstrumentPort{
			Name: "pads", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: "pads", MidiPort: node + "-pads", Node: node,
		})
	}
}

func TestTheListenerOfThePads(t *testing.T) {
	t.Parallel()
	onPads := func(r *recording.Recorder) { r.Spec.Pads = &recording.Pads{Port: "pads", Channel: padChannel} }
	withNotes := func(r *recording.Recorder) { showing(false, true)(r) }
	cases := []struct {
		name   string
		node   string
		change func(*recording.Recorder)
		want   []string
	}{
		{"the pads alone", "node-1", func(*recording.Recorder) {}, []string{"pads"}},
		{"with levels", "node-1", showing(true, false), []string{"pads"}},
		{"with notes", "node-1", withNotes, []string{"keys", "pads"}},
		{"with notes of another machine", "node-2", withNotes, []string{"pads"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addSynth(addPads(c.node))
				w.offerScreen(t, onPads, c.change)
				if got := w.requestsOfTheListener(t); !slices.Equal(got, c.want) {
					t.Errorf("the listener claims %q, want %q", got, c.want)
				}
				expectPads(t, w.recorder(t), conditions.False, reasonListenerStarting)
				w.startListenerPod(t)
				r := w.recorder(t)
				expectPads(t, r, conditions.True, reasonPadsReady, "pads")
				if r.Status.ListenerAddress == "" {
					t.Error("the listener has no address")
				}
				expectNothingPruned(t, clone(r))
				_, live := conditions.Find(r.Status.Conditions, conditionLiveReady)
				if want := r.Spec.Live != nil; live != want {
					t.Errorf("the Recorder has LiveReady: %v, want %v", live, want)
				}
				w.api.edit(recordersKind, practiceKey, func(r object) {
					delete(r["spec"].(object), "pads")
					delete(r["spec"].(object), "live")
				})
				w.wait(second)
				r = w.recorder(t)
				if _, found := conditions.Find(r.Status.Conditions, conditionPadsReady); found || r.Status.ListenerAddress != "" || len(w.listenerClaims(t)) != 0 {
					t.Errorf("the status is %+v, want nothing about pads and no listener", r.Status)
				}
			})
		})
	}
}

// The claim of the notes stays the same, so nobody misses a note when somebody adds
// the pads.
func TestThePadsChangeNothingForTheNotes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(addPads("node-1"))
		w.offerLive(t)
		before := w.listenerClaims(t)
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["pads"] = object{"port": "pads", "channel": 10}
		})
		w.wait(second)
		if after := w.listenerClaims(t); len(after) != 1 || after[0].UID != before[0].UID {
			t.Errorf("the listener has the claims %+v, want the one of before", after)
		}
	})
}

func TestPadsReady(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		studio func(*studio.Studio)
		pads   string
		reason string
		words  []string
	}{
		{"no such port", func(*studio.Studio) {}, "drums", reasonPortNotFound, []string{"drums", studioName}},
		{"a port of the instrument itself", func(*studio.Studio) {}, "out", reasonPortNotFound, []string{"out"}},
		{"the keyboard is off", without("keys"), "keys", reasonPortsMissing, []string{"keys"}},
		{"two devices with the name", func(s *studio.Studio) {
			addPads("node-1")(s)
			s.Status.Instruments = append(s.Status.Instruments, studio.InstrumentStatus{Name: "organ", Ports: []studio.InstrumentPort{
				{Name: "pads", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: "others", MidiPort: "node-1-others", Node: "node-1"},
			}})
		}, "pads", reasonPortAmbiguous, []string{"2", "pads"}},
		{"a Studio that nobody has looked at", func(s *studio.Studio) { s.Status.Conditions = nil }, "keys", reasonNoPorts, []string{"InstrumentsReady"}},
	}
	for _, c := range cases {
		for _, notes := range []bool{false, true} {
			t.Run(c.name+map[bool]string{true: ", with notes"}[notes], func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.addSynth(c.studio)
					w.offerScreen(t, showing(false, notes), func(r *recording.Recorder) { r.Spec.Pads = &recording.Pads{Port: c.pads, Channel: padChannel} })
					expectPads(t, w.recorder(t), conditions.False, c.reason, c.words...)
					if !notes && len(w.listenerClaims(t)) != 0 {
						t.Error("the listener has a claim, want none without the pads")
					}
				})
			})
		}
	}
}

func TestARefusedListenerOfThePadsIsExplained(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.api.overQuota[claimsKind] = true
		w.offerScreen(t, padded)
		expectPads(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { a.overQuota[claimsKind] = false })
		w.wait(firstRefusalDelay + second)
		expectPads(t, w.recorder(t), conditions.False, reasonListenerStarting)
	})
}
