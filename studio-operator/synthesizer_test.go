package main

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// The two jacks of a synthesizer are two cables, and either one can be
// unplugged alone.
func TestAJackThatIsUnpluggedLeavesTheOther(t *testing.T) {
	cases := []struct {
		name    string
		left    plug
		role    string
		missing string
		kept    string
		keptAt  int
		notes   int
	}{
		{"IN is unplugged", synthOut, "out", "MIDI IN", "MIDI OUT", 2, 2},
		{"OUT is unplugged", synthIn, "in", "MIDI OUT", "MIDI IN", 1, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newMidiWorld(t)
				w.run(t)
				w.plugIn(keysOut, keysIn, c.left)
				w.putSynthesizer(map[string]any{c.role: c.left.port()})
				w.waitForIdle()

				w.expectAudioReady(t)
				w.expectInstruments(t, conditions.False, reasonMidiPortNotFound, "synth: ", `"jv-2080"`, c.missing, conditionPortsFound)
				ready, _ := conditions.Find(w.api.studio(t, "practice-room").Status.Conditions, studio.ConditionInstrumentsReady)
				if strings.Contains(ready.Message, c.kept) {
					t.Errorf("the message is %q, want nothing about %s", ready.Message, c.kept)
				}
				got := w.instrument(t)
				if len(got.Ports) != 3 || got.Ports[c.keptAt].MidiPort != c.left.port() || got.Ports[c.keptAt].Selector == "" || len(got.NotePorts()) != c.notes {
					t.Errorf("the ports are %+v, want both jacks, with %s found and %d ports with notes", got.Ports, c.left.port(), c.notes)
				}

				w.plugIn(keysOut, keysIn, synthIn, synthOut)
				w.putSynthesizer(map[string]any{"in": synthIn.port(), "out": synthOut.port()})
				w.waitForIdle()
				w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
			})
		})
	}
}

// Nothing but the spec and the condition of the Synthesizer changes here,
// so each step also checks that such a change starts a pass.
func TestOnlyADeclaredOutCanBeMissing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		oneWay, ports := bothJacks(), map[string]any{"in": synthIn.port()}
		delete(oneWay, "midiOut")
		found := conditions.Condition{Type: conditionPortsFound, Status: conditions.True, ObservedGeneration: 1, Reason: "PortsFound"}
		w.api.remove(synthesizersPath, "jv-2080")
		w.api.put(synthesizersPath, synthesizerWith(oneWay, ports, found))
		w.run(t)
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
		if got := w.instrument(t).Ports; len(got) != 2 {
			t.Errorf("the ports are %+v, want keys and in", got)
		}

		w.api.put(synthesizersPath, synthesizerWith(bothJacks(), ports, found))
		w.waitForIdle()
		w.expectInstruments(t, conditions.False, reasonSynthesizerPortsUnknown, "synth: out:", "MIDI OUT")

		found.Status, found.Reason, found.ObservedGeneration = conditions.False, "NoMatch", 2
		w.api.put(synthesizersPath, synthesizerWith(bothJacks(), ports, found))
		w.waitForIdle()
		w.expectInstruments(t, conditions.False, reasonMidiPortNotFound, "synth: out:", "MIDI OUT")

		found.Status, found.Reason, found.ObservedGeneration = conditions.True, "PortsFound", 3
		w.api.put(synthesizersPath, synthesizerWith(oneWay, ports, found))
		w.waitForIdle()
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
	})
}
