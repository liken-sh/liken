package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const keysSelector = `device.attributes["midi.liken.sh"].vendor == "09e8"`

// plug is one MIDI port as midi-operator publishes it: a MidiPort and a
// device of the machine's ResourceSlice.
type plug struct{ node, device, vendor, direction string }

var (
	keysOut  = plug{"node-1", "usb-09e8-0049", "09e8", "Source"}
	keysIn   = plug{"node-1", "usb-09e8-0049", "09e8", "Destination"}
	synthIn  = plug{"node-1", "usb-1397-00d4", "1397", "Destination"}
	synthOut = plug{"node-1", "usb-1397-00d4", "1397", "Source"}
)

func (p plug) deviceName() string {
	return fmt.Sprintf("%s-port-1-%s", p.device, strings.ToLower(p.direction))
}

func (p plug) port() string { return p.node + "-" + p.deviceName() }

// published returns the device, with the attributes that a selector
// reads.
func (p plug) published() resourceapi.Device {
	device := audioDevice(p.deviceName(), map[string]string{
		"vendor": p.vendor, "direction": p.direction, "node": p.node, "device": p.node + "-" + p.device,
	})
	number := int64(1)
	device.Attributes["port"] = resourceapi.DeviceAttribute{IntValue: &number}
	return device
}

// plugIn makes these the only MIDI ports of node-1.
func (w *world) plugIn(plugs ...plug) {
	var devices []resourceapi.Device
	for _, p := range []plug{keysOut, keysIn, synthIn, synthOut} {
		w.api.change(func(a *fakeAPI) {
			if held, exists := a.objects[portsPath][p.port()]; exists && !slices.Contains(plugs, p) {
				a.store(portsPath, p.port(), held, "DELETED")
			}
		})
	}
	for _, p := range plugs {
		devices = append(devices, p.published())
		w.api.put(portsPath, map[string]any{
			"metadata": map[string]any{"name": p.port()}, "status": map[string]any{"node": p.node, "direction": p.direction},
		})
	}
	w.api.put(slicesPath, midiSlice("node-1", devices...))
}

func midiSlice(node string, devices ...resourceapi.Device) resourceapi.ResourceSlice {
	s := slice(node, devices...)
	s.Name, s.Spec.Driver = node+"-midi.liken.sh", "midi.liken.sh"
	return s
}

func (w *world) connect(from, to plug, status conditions.Status) {
	w.api.put(connectionsPath, map[string]any{
		"metadata": map[string]any{"name": "keys-to-synth"},
		"status": map[string]any{"from": from.port(), "to": to.port(), "conditions": []conditions.Condition{
			{Type: "Connected", Status: status, Reason: "PortsConnected"},
		}},
	})
}

// putSynthesizer stores a Synthesizer with both jacks. midi-operator found
// these ports for them.
func (w *world) putSynthesizer(ports map[string]any) {
	found := conditions.Condition{Type: conditionPortsFound, Status: conditions.True, ObservedGeneration: 1, Reason: "PortsFound"}
	if len(ports) < 2 {
		found.Status, found.Reason = conditions.False, "NoMatch"
	}
	w.api.put(synthesizersPath, synthesizerWith(bothJacks(), ports, found))
}

func bothJacks() map[string]any {
	selector := map[string]any{"selector": `device.attributes["midi.liken.sh"].vendor == "1397"`}
	return map[string]any{"midiIn": selector, "midiOut": selector, "roland": map[string]any{}}
}

func synthesizerWith(spec, ports map[string]any, held ...conditions.Condition) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"name": "jv-2080"}, "spec": spec,
		"status": map[string]any{"ports": ports, "conditions": held},
	}
}

// withSynth adds a keyboard that plays a synthesizer to the practice
// room, whose sound comes back on both channels.
func withSynth(s studio.Studio) studio.Studio {
	s.Spec.Instruments = []studio.Instrument{{
		Name: "synth", Synthesizer: "jv-2080", Returns: []string{"drums"},
		PlayedFrom: []studio.PlayedFrom{{Name: "keys", PortSelector: studio.PortSelector{Class: studio.DefaultPortClass, Selector: keysSelector}}},
	}}
	return s
}

// newMidiWorld has the Mixer rack, both directions of a keyboard and of a
// synthesizer, and a connection between the two.
func newMidiWorld(t *testing.T) *world {
	w := newWorld(t)
	w.api.put(classesPath, deviceClass(studio.DefaultPortClass, `device.driver == "midi.liken.sh"`))
	w.plugIn(keysOut, keysIn, synthIn, synthOut)
	w.connect(keysOut, synthIn, conditions.True)
	w.putSynthesizer(map[string]any{"in": synthIn.port(), "out": synthOut.port()})
	w.api.put(studio.MixersPath, rackMixer())
	w.api.put(studio.StudiosPath, withSynth(practiceRoom()))
	return w
}

func (w *world) instrument(t *testing.T) studio.InstrumentStatus {
	t.Helper()
	got := w.api.studio(t, "practice-room").Status.Instruments
	if len(got) != 1 {
		t.Fatalf("the instruments are %+v, want one", got)
	}
	return got[0]
}

func (w *world) expectInstruments(t *testing.T, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, studio.ConditionInstrumentsReady, status, reason, words...)
}

func TestAnInstrumentHasItsPortsAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound, "synth", "keys")
		got := w.instrument(t)
		connected := true
		want := studio.InstrumentStatus{
			Name: "synth", Synthesizer: "jv-2080",
			Ports: []studio.InstrumentPort{
				{Name: "keys", Role: studio.RolePlayedFrom, Class: "midi-port", MidiPort: keysOut.port(), Node: "node-1", Connected: &connected},
				{Name: "in", Role: studio.RoleIn, Class: "midi-port", MidiPort: synthIn.port(), Node: "node-1"},
				{Name: "out", Role: studio.RoleOut, Class: "midi-port", MidiPort: synthOut.port(), Node: "node-1"},
			},
			Returns: []studio.InstrumentReturn{{Channel: "kick", Source: "rack", Number: 1}, {Channel: "snare", Source: "rack", Number: 2}},
		}
		for index := range got.Ports {
			got.Ports[index].Selector = ""
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the instrument is %+v, want %+v", got, want)
		}
	})
}

// The scheduler takes any device that matches a claim. The selector of
// the keyboard matches both of its directions, so the one in the status
// has to match a single device.
func TestTheSelectorsInTheStatusMatchOneDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		commented := withSynth(practiceRoom())
		commented.Spec.Instruments[0].PlayedFrom[0].Selector = "// the keyboard\n" + keysSelector + " // or true"
		w.api.put(studio.StudiosPath, commented)
		w.run(t)
		slices := []resourceapi.ResourceSlice{midiSlice("node-1", keysOut.published(), keysIn.published(), synthIn.published(), synthOut.published())}
		classes := []resourceapi.DeviceClass{deviceClass("midi-port", `device.driver == "midi.liken.sh"`)}
		find := newFinder(newSelectors(), slices, classes, nil, false)
		for index, want := range []plug{keysOut, synthIn, synthOut} {
			port := w.instrument(t).Ports[index]
			matches, err := find.matches(t.Context(), classes[0], port.Selector)
			if err != nil || len(matches) != 1 || matches[0].Name != want.deviceName() {
				t.Errorf("the selector %q matches %v, %v, want only %s", port.Selector, matches, err, want.deviceName())
			}
		}
	})
}

// The keyboard leaves and comes back while the audio stays ready.
func TestAPortThatLeavesAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		w.plugIn(synthIn, synthOut)
		w.waitForIdle()
		w.expectInstruments(t, conditions.False, reasonNoMatch, "synth: keys:")
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
		if keys := w.instrument(t).Ports[0]; keys.MidiPort != "" || keys.Node != "" || *keys.Connected || keys.Selector == "" {
			t.Errorf("the port is %+v, want the selector with no MidiPort", keys)
		}

		w.plugIn(keysOut, keysIn, synthIn, synthOut)
		w.waitForIdle()
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
	})
}

// While a claim holds an unplugged port, midi-operator keeps its device
// in the slice with a taint and deletes its MidiPort.
func TestAnUnpluggedPortThatAClaimHoldsIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		w.plugIn(synthIn, synthOut)
		held := keysOut.published()
		held.Taints = []resourceapi.DeviceTaint{{Key: disconnectedTaint, Effect: resourceapi.DeviceTaintEffectNoSchedule}}
		w.api.put(slicesPath, midiSlice("node-1", held, synthIn.published(), synthOut.published()))
		w.waitForIdle()
		w.expectInstruments(t, conditions.False, reasonNoMatch, "synth: keys:")
	})
}

func TestAnInstrumentThatIsNotReadySaysWhy(t *testing.T) {
	second := plug{"node-1", "usb-09e8-0050", "09e8", "Source"}
	cases := []struct {
		name   string
		change func(w *world)
		status conditions.Status
		reason string
		words  []string
	}{
		{"no midi-operator", func(w *world) {
			w.api.change(func(a *fakeAPI) {
				a.missing = map[string]bool{portsPath: true, connectionsPath: true, synthesizersPath: true}
			})
		}, conditions.False, reasonMidiPortKindMissing, []string{"install midi-operator", "https://liken.sh/midi/docs/guides/install/"}},
		{"a midi-operator with no Synthesizer", func(w *world) {
			w.api.change(func(a *fakeAPI) { a.missing = map[string]bool{synthesizersPath: true} })
		}, conditions.False, reasonSynthesizerKindMissing, []string{"synth:", "upgrade midi-operator"}},
		{"no class", func(w *world) { w.api.remove(classesPath, "midi-port") },
			conditions.False, reasonDeviceClassNotFound, []string{`"midi-port"`, "https://liken.sh/midi/docs/guides/claim-a-port/"}},
		{"two keyboards", func(w *world) {
			w.api.put(slicesPath, midiSlice("node-1", keysOut.published(), second.published(), synthIn.published(), synthOut.published()))
		}, conditions.False, reasonSeveralMatches, []string{"synth: keys:", "match 2 devices", second.deviceName()}},
		{"a pool that isn't complete", func(w *world) {
			partial := midiSlice("node-1", keysOut.published(), synthIn.published(), synthOut.published())
			partial.Spec.Pool.ResourceSliceCount = 2
			w.api.put(slicesPath, partial)
		}, conditions.Unknown, reasonPoolIncomplete, []string{"midi.liken.sh"}},
		{"a class of other devices", func(w *world) { w.api.put(classesPath, deviceClass("midi-port", `device.driver == "audio.liken.sh"`)) },
			conditions.False, reasonSelectorError, []string{"no such key"}},
		{"a device with no MidiPort", func(w *world) { w.api.remove(portsPath, keysOut.port()) },
			conditions.False, reasonMidiPortNotFound, []string{keysOut.deviceName()}},
		{"no Synthesizer", func(w *world) { w.api.remove(synthesizersPath, "jv-2080") },
			conditions.False, reasonSynthesizerNotFound, []string{`"jv-2080"`}},
		{"a Synthesizer that midi-operator hasn't seen", func(w *world) { w.api.put(synthesizersPath, synthesizerWith(bothJacks(), nil)) },
			conditions.False, reasonSynthesizerPortsUnknown, []string{`"jv-2080"`, "MIDI IN", "MIDI OUT"}},
		{"a Synthesizer with no ports", func(w *world) { w.putSynthesizer(nil) },
			conditions.False, reasonMidiPortNotFound, []string{`"jv-2080"`, "MIDI IN", "MIDI OUT", conditionPortsFound}},
		{"a Synthesizer that is unplugged", func(w *world) { w.plugIn(keysOut, keysIn) },
			conditions.False, reasonMidiPortNotFound, []string{"synth: in:", synthIn.port()}},
		{"an unknown return", func(w *world) {
			typo := withSynth(practiceRoom())
			typo.Spec.Instruments[0].Returns = []string{"cowbell"}
			w.api.put(studio.StudiosPath, typo)
		}, conditions.False, reasonReturnNotFound, []string{`"cowbell"`}},
		{"a wiring with a fault", func(w *world) {
			faulty := withSynth(practiceRoom())
			faulty.Spec.Groups[0].Members = []string{"cowbell"}
			w.api.put(studio.StudiosPath, faulty)
		}, conditions.False, reasonWiringInvalid, []string{"WiringValid"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newMidiWorld(t)
				c.change(w)
				w.run(t)
				w.expectInstruments(t, c.status, c.reason, c.words...)
				if c.reason != reasonWiringInvalid {
					expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
				}
			})
		})
	}
}

// One pod records the audio and the notes, so everything has to be on
// one machine.
func TestAPortOnAnotherNodeThanTheAudioIsNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.api.put(sourcesPath, readySource("rack-usb", "node-2"))
		w.run(t)
		w.expectInstruments(t, conditions.False, reasonPortsOnSeveralNodes, `"node-1"`, `"node-2"`)
	})
}

// A person can want the keyboard's own sound, or a cable between the two
// instruments, so a missing MidiConnection isn't a fault.
func TestAKeyboardWithNoConnectionIsReportedAndReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.connect(keysOut, synthIn, conditions.False)
		w.run(t)
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound, `no MidiConnection carries "keys" to "synth"`)
		if *w.instrument(t).Ports[0].Connected {
			t.Error("the keyboard is connected, want false")
		}

		w.connect(keysOut, synthIn, conditions.True)
		w.waitForIdle()
		if !*w.instrument(t).Ports[0].Connected {
			t.Error("the keyboard isn't connected after the MidiConnection was")
		}
	})
}

func TestAnInstrumentWithAPortNeedsNoSynthesizer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.api.change(func(a *fakeAPI) { a.missing = map[string]bool{synthesizersPath: true} })
		module := withSynth(practiceRoom())
		module.Spec.Instruments[0].Synthesizer = ""
		// An object that was stored without the CRD's default.
		module.Spec.Instruments[0].Port = &studio.PortSelector{Selector: `device.attributes["midi.liken.sh"].vendor == "1397"`}
		w.api.put(studio.StudiosPath, module)
		w.run(t)
		w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
		got := w.instrument(t)
		if len(got.Ports) != 2 || got.Ports[1].Role != studio.RoleIn || got.Ports[1].MidiPort != synthIn.port() || !*got.Ports[0].Connected {
			t.Errorf("the ports are %+v, want keys, and in on %s", got.Ports, synthIn.port())
		}
	})
}

// A Studio with no instruments sees nothing of this, also in a cluster
// that has no MIDI kinds.
func TestAStudioWithoutInstrumentsHasNoNewCondition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) {
			a.missing = map[string]bool{portsPath: true, connectionsPath: true, synthesizersPath: true}
		})
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourcesReady)
		if len(got.Conditions) != 2 || got.Instruments != nil {
			t.Errorf("the status has the conditions %+v and the instruments %+v, want WiringValid, Ready, and none", got.Conditions, got.Instruments)
		}
	})
}

func TestTheConditionGoesWithTheLastInstrument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		w.api.put(studio.StudiosPath, practiceRoom())
		w.waitForIdle()
		got := w.api.studio(t, "practice-room").Status
		if _, found := conditions.Find(got.Conditions, studio.ConditionInstrumentsReady); found || got.Instruments != nil {
			t.Errorf("the status is %+v, want no InstrumentsReady and no instruments", got)
		}
	})
}

func TestAnIdleOperatorWithInstrumentsWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		before := w.api.writeCount()
		w.plugIn(keysOut, keysIn, synthIn, synthOut)
		time.Sleep(time.Hour)
		synctest.Wait()
		if after := w.api.writeCount(); after != before {
			t.Errorf("the operator wrote %d statuses in an idle hour, want none", after-before)
		}
	})
}

// A tap that the mix changes is worth a warning, and it doesn't stop a
// recording.
func TestATapThatFollowsTheMixIsInTheMessageOfReady(t *testing.T) {
	cases := []struct {
		name  string
		taps  [2]int
		words []string
		none  string
	}{
		{"neither", [2]int{0, 4}, nil, "the mix changes"},
		{"the mute", [2]int{0, 5}, []string{"the mix changes what you record", "a mute silences snare"}, "fader"},
		{"both", [2]int{10, 1}, []string{"a mute or the fader changes kick", "a mute silences snare"}, "changes snare"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.mixer.Preset("/routing/usb/01/pos", c.taps[0])
				w.mixer.Preset("/routing/usb/02/pos", c.taps[1])
				w.api.put(studio.MixersPath, rackMixer())
				w.api.put(studio.StudiosPath, practiceRoom())
				w.run(t)
				held := w.api.studio(t, "practice-room").Status.Conditions
				expectCondition(t, held, conditionReady, conditions.True, reasonSourcesReady, c.words...)
				if ready, _ := conditions.Find(held, conditionReady); strings.Contains(strings.ToLower(ready.Message), c.none) {
					t.Errorf("the message is %q, want nothing about %q", ready.Message, c.none)
				}
			})
		})
	}
}
