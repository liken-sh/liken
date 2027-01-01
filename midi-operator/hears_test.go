package main

// What a Sequencer hears beside its clock. Two people play here: somebody
// has the keyboard, which plays the synthesizer too, and the bass is a
// Sequencer that hears the keyboard.

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	// The bass has the first two cables of card 7. Its clock and its notes
	// are on 44:0, and it hears the keyboard on 45:0.
	bassToSynth = "44:0 24:0"
	keysToBass  = "20:0 45:0"
)

// withBass returns the world of cast, where the keyboard plays the
// synthesizer. In place of the drums, it has a bass that hears the
// keyboard, whose program doesn't run yet.
func withBass(t *testing.T, change func(*world, *sequencerSpec)) *world {
	t.Helper()
	return cast(t, func(w *world, s *sequencerObject) {
		w.declare("keys-to-synth", keysSelector, synthSelector)
		s.Spec.Image, s.Spec.Plays.Channel = "bass:1", 2
		s.Spec.Hears = []hears{{Name: "chords", Selector: keysSelector, Channel: 1}}
		if change != nil {
			change(w, &s.Spec)
		}
	})
}

func TestABassHearsTheKeyboard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		environment := w.mustPrepare(t, w.schedule(t, "drums"))
		w.setPodStatus("drums", runs(0, up, ""))
		expectSame(t, "the variables of the claim", environment, []string{
			"MIDI_DEVICE_CHORDS=/dev/snd/midiC7D1", "MIDI_DEVICE_CHORDS_1=/dev/snd/midiC7D1",
			"MIDI_DEVICE_CLOCK=/dev/snd/midiC7D0", "MIDI_DEVICE_CLOCK_1=/dev/snd/midiC7D0",
			"MIDI_DEVICE_OUT=/dev/snd/midiC7D0", "MIDI_DEVICE_OUT_1=/dev/snd/midiC7D0",
		})
		program := w.pod(t, "drums").Spec.Containers[0]
		var channels, requests []string
		for _, each := range program.Env {
			channels = append(channels, each.Name+"="+each.Value)
		}
		for _, each := range program.Resources.Claims {
			requests = append(requests, each.Request)
		}
		expectSame(t, "the pod's own variables", channels, []string{"MIDI_CHANNEL_OUT=2", "MIDI_CHANNEL_CHORDS=1"})
		expectSame(t, "the requests of the container", requests, []string{"clock", "out", "chords"})
		w.expectConnected(t, keysToSynth, keysToBass, bassToSynth)
		w.expectReady(t, conditions.True, reasonCablesConnected, synthPort)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound, keysPort+" as chords")
		if got := w.sequencer(t).Status.Hears; !slices.Equal(got, []heardPort{{Name: "chords", Port: keysPort}}) {
			t.Errorf("status.hears is %+v, want the keyboard as chords", got)
		}
	})
}

// An entry without a channel is for every channel, and the program gets no
// variable that says otherwise.
func TestAnEntryWithoutAChannelNamesNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(_ *world, s *sequencerSpec) { s.Hears[0].Channel = 0 })
		if got := w.pod(t, "drums").Spec.Containers[0].Env; len(got) != 1 || got[0].Name != "MIDI_CHANNEL_OUT" {
			t.Errorf("the pod's own variables are %+v, want MIDI_CHANNEL_OUT alone", got)
		}
	})
}

// Somebody holds a chord on the keyboard, and the synthesizer plays it. No
// step of the bass's life may touch the connection between the two, or a
// channel that isn't the bass's.
func TestTheKeyboardPlaysOnWhateverTheBassDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.expectDone(t, "connect "+keysToSynth)
		claim := w.runPod(t, "drums")
		w.expectDone(t, "connect "+bassToSynth, "connect "+keysToBass)
		w.setPodStatus("drums", runs(1, up, ""))
		w.expectDone(t, "silence 24:0 [2]")
		w.respec(t, func(s *sequencerSpec) { s.Muted = true })
		w.expectDone(t, "disconnect "+bassToSynth, "silence 24:0 [2]")
		w.respec(t, func(s *sequencerSpec) { s.Muted = false })
		w.expectDone(t, "connect "+bassToSynth)
		w.api.remove(sequencersIn, "drums")
		settle()
		w.unprepare(t, claim)
		w.expectConnected(t, keysToSynth)
		for _, each := range w.router.take() {
			if strings.HasPrefix(each, "disconnect "+keysToSynth) || strings.HasPrefix(each, "silence") && each != "silence 24:0 [2]" {
				t.Errorf("the operator did %q, which somebody hears on the keyboard", each)
			}
		}
	})
}

func TestARestartOfTheOperatorKeepsWhatABassHears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice, "chords="+keysDevice))
		stop()
		w.router.take()
		w.startNode(t, stage, w.router)
		settle()
		w.expectDone(t, shuffle)
		w.expectConnected(t, keysToBass, bassToSynth)
	})
}

// The clock and the notes share a cable, and each entry has one of its own.
// So a keyboard's Program Change can't select the program's pattern.
func TestTheCablesOfASequencer(t *testing.T) {
	cases := []struct {
		name      string
		hears     []string
		connected []string
	}{
		{"nothing", nil, []string{"44:0 24:0"}},
		{"a keyboard", []string{"chords=" + keysDevice}, []string{"20:0 45:0", "44:0 24:0"}},
		{"two entries", []string{"chords=" + keysDevice, "kick=" + synthOutDevice}, []string{"20:0 45:0", "24:0 46:0", "44:0 24:0"}},
		{"one keyboard twice", []string{"chords=" + keysDevice, "melody=" + keysDevice}, []string{"20:0 45:0", "20:0 46:0", "44:0 24:0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				w.api.put(sequencersIn, "drums", drums())
				w.startNode(t, stage, w.router)
				claim := w.allocateFor(t, "drums", append([]string{"clock=" + bandSource, "out=" + synthDevice}, c.hears...)...)
				_, nodes, refused := w.prepare(t, claim)
				if refused != "" {
					t.Fatalf("the claim was refused: %s", refused)
				}
				w.expectConnected(t, c.connected...)
				if want := 2 + len(c.hears); len(nodes) != want { // one of them is the card's control node
					t.Errorf("the container gets the nodes %q, want %d", nodes, want)
				}
			})
		})
	}
}

// The program runs as the user of its image, and the runtime would give it
// a node twice when the file lists it twice.
func TestTheNodesOfASequencerThatHears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		claim := w.runPod(t, "drums")
		body, err := os.ReadFile(cdiFile(w.router.cdi(), claim.Uid))
		must(t, err)
		var spec cdiSpec
		must(t, json.Unmarshal(body, &spec))
		var nodes []string
		for _, device := range spec.Devices {
			for _, node := range device.ContainerEdits.DeviceNodes {
				nodes = append(nodes, fmt.Sprintf("%s %#o", node.Path, node.FileMode))
			}
		}
		expectSame(t, "the nodes", nodes, []string{"/dev/snd/midiC7D0 0666", "/dev/snd/controlC7 0666", "/dev/snd/midiC7D1 0666"})
	})
}

// A cable of the claim that a restart of the machine took away gets a new
// one, and the others stay. The program has them open.
func TestASequencerKeepsTheCablesThatAreLeft(t *testing.T) {
	cases := []struct {
		name string
		lost int
		want []string
	}{
		{"what it hears", 1, []string{"20:0 46:0", "44:0 24:0"}},
		{"its clock and its notes", 0, []string{"20:0 45:0", "46:0 24:0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				w.api.put(sequencersIn, "drums", drums())
				w.startNode(t, stage, w.router)
				claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice, "chords="+keysDevice)
				w.mustPrepare(t, claim)
				w.router.removeCable(7, c.lost)
				settle()
				w.mustPrepare(t, claim)
				w.expectConnected(t, c.want...)
			})
		})
	}
}

// removeCable takes one cable of a card away.
func (r *fakeRouter) removeCable(card, device int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := cableAt(card, device)
	delete(r.ports, at)
	for c := range r.connections {
		if c.From == at || c.To == at {
			delete(r.connections, c)
		}
	}
	r.announce()
}

func TestABassWaitsForAsManyCablesAsItNeeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(w *world, _ *sequencerSpec) {
			for _, device := range []int{1, 2, 3} {
				w.router.removeCable(7, device)
			}
		})
		w.expectReady(t, conditions.False, reasonNoFreeCable, "1 free", "needs 2", "second card", "snd_virmidi.enable")
		_, _, refused := w.prepare(t, w.schedule(t, "drums"))
		if !strings.Contains(refused, "needs 2 virtual MIDI cables, and 1 of") {
			t.Errorf("the kubelet shows %q, want how many cables the claim needs", refused)
		}
		w.router.addCables(t, 9, 4)
		settle()
		w.expectReady(t, conditions.False, reasonStarting)
		w.runPod(t, "drums")
		w.expectReady(t, conditions.True, reasonCablesConnected)
	})
}

// The bass plays its last chord on, so its pod stays. Its cable gets the
// end of every note, because nobody will lift those keys.
func TestABassOutlivesItsKeyboard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		uid := w.pod(t, "drums").UID
		w.router.take()
		w.router.unplug(t, 1)
		settle()
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectHearing(t, "drums", conditions.False, reasonNoMatch, "spec.hears[chords].selector")
		w.expectDone(t, "silence 45:0", "silence 24:0")
		w.expectConnected(t, bassToSynth)
		if status := w.sequencer(t).Status; status.Port != drumsPort || len(status.Hears) != 1 {
			t.Errorf("the status is %+v, want the ports from before", status)
		}
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound)
		w.expectConnected(t, keysToSynth, keysToBass, bassToSynth)
		if w.pod(t, "drums").UID != uid {
			t.Error("the pod was replaced")
		}
	})
}

// The keyboard comes back in another USB port, as card 3. The bass plays on, and
// the cable that it has open brings the notes of the new port. Nobody may have
// seen the time without a keyboard.
func TestABassHearsTheKeyboardInAnotherPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
		w.router.take()
		w.router.unplug(t, 1)
		w.router.plug(t, 3, "1-1", keyboard)
		settle()
		if w.pod(t, "drums").UID != pod || w.uidOf("drums") != claim {
			t.Error("the pod or the claim was replaced")
		}
		moved := "stage-usb-09e8-0049-1-1-port-1-source"
		if got := w.sequencer(t).Status.Hears; !slices.Equal(got, []heardPort{{Name: "chords", Port: moved}}) {
			t.Errorf("status.hears is %+v, want the keyboard in the other port", got)
		}
		w.expectConnected(t, "28:0 24:0", "28:0 45:0", bassToSynth)
		if done := w.router.take(); !slices.Contains(done, "silence 45:0") {
			t.Errorf("the operator did %q, want the end of the notes of the old port", done)
		}
		if got := w.offered(t); slices.ContainsFunc(got, func(each string) bool { return strings.HasPrefix(each, keysDevice) }) {
			t.Errorf("the slice offers %q, want nothing of the old port, which no claim has", got)
		}
		if got := w.port(t, drumsPort).Hears; !slices.Equal(got, []portConnection{{Port: moved, Connected: true}}) {
			t.Errorf("the port hears %+v, want the keyboard in the other port", got)
		}
	})
}

func TestTheKernelRefusesAKeyboardThatReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		w.router.unplug(t, 1)
		settle()
		w.router.setBusy(cableAt(7, 1), true)
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectHearing(t, "drums", conditions.False, reasonConnectFailed, keysPort+" in spec.hears[chords] to the program", sequencer.ErrBusy.Error())
		w.router.setBusy(cableAt(7, 1), false)
		time.Sleep(time.Hour) // The operator tries again.
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound)
		if got := w.port(t, drumsPort).Hears; !slices.Equal(got, []portConnection{{Port: keysPort, Connected: true}}) {
			t.Errorf("the port hears %+v, want the keyboard", got)
		}
	})
}

func withClaimOfAnEarlierRelease(t *testing.T) *world {
	t.Helper()
	w := band(t)
	w.api.put(sequencersIn, "drums", drums())
	stop := w.startNode(t, stage, w.router)
	claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice, "chords="+keysDevice)
	w.mustPrepare(t, claim)
	stop()
	holds, err := readHolds(w.router.cdi())
	must(t, err)
	for i := range holds[claim.Uid] {
		holds[claim.Uid][i].Cable = cable{7, i}
	}
	must(t, writeHolds(w.router.cdi(), claim.Uid, holds[claim.Uid]))
	w.router.take()
	return w
}

// The node's pod of an earlier release prepared this claim while the matcher
// was new already. Its clock and its notes have a cable each, and the program
// has them open. The pattern goes to the clock's.
func TestThePatternOfAClaimThatAnEarlierReleasePrepared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withClaimOfAnEarlierRelease(t)
		w.startNode(t, stage, w.router)
		settle()
		if done := w.router.take(); !slices.Contains(done, "send c905 44:0") {
			t.Errorf("the operator did %q, want the pattern on 44:0, where the program hears its clock", done)
		}
	})
}

// Each bar repeats the pattern on the same cable.
func TestEachBarSelectsThePatternOnTheCableOfTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withClaimOfAnEarlierRelease(t)
		w.startNode(t, stage, w.router)
		e := w.startEngine(t)
		w.router.take()
		e.play(2)
		w.expectDone(t, shuffle, shuffle)
	})
}

func TestASecondKeyboardDoesNotTakeOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		pod := w.pod(t, "drums").UID
		w.router.plug(t, 3, "1-1", keyboard) // Its name comes first in the list.
		settle()
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound, keysPort)
		if w.pod(t, "drums").UID != pod {
			t.Error("the pod was replaced")
		}
	})
}

// connectedEver returns the connections that the operator made from an address,
// also the ones that it has ended.
func (r *fakeRouter) connectedEver(from sequencer.Address) []string {
	var made []string
	for _, each := range r.take() {
		if link, is := strings.CutPrefix(each, "connect "); is && strings.HasPrefix(link, from.String()+" ") {
			made = append(made, link)
		}
	}
	return made
}

// The program starts without the port, and hears nothing. The clock, which the
// claim asks for in its place, never reaches that cable.
func TestABassPlaysWithoutWhatItHears(t *testing.T) {
	hear := func(selector string) func(*world, *sequencerSpec) {
		return func(_ *world, s *sequencerSpec) { s.Hears[0].Selector = selector }
	}
	cases := []struct {
		name   string
		change func(*world, *sequencerSpec)
		reason string
		word   string
	}{
		{"nothing matches", hear("false"), reasonNoMatch, "spec.hears[chords].selector"},
		{"two match", func(w *world, _ *sequencerSpec) { w.router.plug(t, 3, "1-1", keyboard) }, reasonSeveralMatches, "spec.hears[chords].selector"},
		{"a mistake in the selector", hear("device."), reasonInvalidSelector, "spec.hears[chords].selector"},
		{"itself", hear(`device.attributes["midi.liken.sh"].sequencer == "drums"`), reasonNoMatch, "spec.hears[chords].selector"},
		{"a keyboard on another machine", func(w *world, s *sequencerSpec) {
			w.setReady(booth, true)
			w.api.put(portsPath, "booth-keys", port("booth-keys", booth, midiPortStatus{Direction: source, Port: 1, Vendor: "0582"}))
			w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Spec: midiClockSpec{NodeName: stage}})
			s.Hears[0].Selector = `device.attributes["midi.liken.sh"].vendor == "0582"`
		}, reasonDifferentMachines, "booth-keys"},
		{"a mistake and another machine", func(w *world, s *sequencerSpec) {
			s.Hears[0].Selector = "false"
			s.Hears = append(s.Hears, hears{Name: "melody", Selector: "device."})
		}, reasonInvalidSelector, "spec.hears[chords].selector"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withBass(t, c.change)
				w.expectHearing(t, "drums", conditions.False, c.reason, c.word)
				e := w.startEngine(t)
				w.runPod(t, "drums")
				e.play(1)
				w.expectReady(t, conditions.True, reasonCablesConnected)
				w.expectHearing(t, "drums", conditions.False, c.reason, c.word)
				expectSame(t, "what the clock's sender reaches", w.router.connectedEver(e.at), []string{"44:0 45:0"})
				if got := w.sequencer(t).Status.Hears; got != nil {
					t.Errorf("status.hears is %+v, want none", got)
				}
			})
		})
	}
}

// A person changes the entry of a bass that plays, and names the bass.
func TestABassNeverHearsItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		claim := w.runPod(t, "drums")
		w.respec(t, func(s *sequencerSpec) {
			s.Hears[0].Selector = `device.attributes["midi.liken.sh"].sequencer == "drums"`
		})
		w.unprepare(t, claim)
		w.expectHearing(t, "drums", conditions.False, reasonNoMatch)
		if got := w.sequencer(t).Status.Hears; got != nil {
			t.Errorf("status.hears is %+v, want none for the new selector", got)
		}
		w.runPod(t, "drums")
		w.expectConnected(t, keysToSynth, bassToSynth)
	})
}

func TestWhatAChangeOfWhatItHearsReplaces(t *testing.T) {
	cases := []struct {
		name   string
		change func(*sequencerSpec)
	}{
		{"its channel", func(s *sequencerSpec) { s.Hears[0].Channel = 3 }},
		{"its name", func(s *sequencerSpec) { s.Hears[0].Name = "melody" }},
		{"another port", func(s *sequencerSpec) { s.Hears[0].Selector = `device.attributes["midi.liken.sh"].vendor == "1397"` }},
		{"no entry", func(s *sequencerSpec) { s.Hears = nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := withBass(t, nil)
				w.runPod(t, "drums")
				pod, claim := w.pod(t, "drums").UID, w.uidOf("drums")
				w.respec(t, c.change)
				if w.pod(t, "drums").UID == pod || w.uidOf("drums") == claim {
					t.Error("the pod or the claim is still the one from before")
				}
			})
		})
	}
}

// As in TestTheVersionsOfAProgramStayTheSameInEachRelease.
func TestTheVersionsOfABassStayTheSameInEachRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		claim := stored[resourceapi.ResourceClaim](t, w.api, claimsPath, "drums")
		expectSame(t, "the versions", []string{
			"pod " + w.pod(t, "drums").Annotations[specAnnotation], "claim " + claim.Annotations[specAnnotation], "wish " + claim.Annotations[wishAnnotation],
		}, []string{"pod 994bc49f79f9eabe", "claim bbd4134b77f506c1", "wish 1aead1f25d01218f"})
	})
}

// The kubelet shows the kernel's error on the pod, and the claim keeps no
// cable.
func TestTheKernelRefusesWhatABassHears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.router.setBusy(cableAt(7, 1), true)
		_, _, refused := w.prepare(t, w.schedule(t, "drums"))
		if !strings.Contains(refused, sequencer.ErrBusy.Error()) {
			t.Errorf("the kubelet shows %q, want the kernel's error", refused)
		}
		w.expectConnected(t, keysToSynth)
		w.setPodStatus("drums", corev1.PodStatus{Phase: corev1.PodPending})
		w.expectReady(t, conditions.False, reasonStarting)
	})
}

// A keyboard comes back while the instrument is unplugged. The operator
// connects nothing for the program then.
func TestHearingIsUnknownWithoutAnInstrument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, func(w *world, _ *sequencerSpec) { w.router.unplug(t, 1) })
		w.runPod(t, "drums")
		w.router.unplug(t, 2)
		settle()
		w.expectHearing(t, "drums", conditions.False, reasonNoMatch, "spec.hears[chords].selector")
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		w.expectReady(t, conditions.False, reasonNoMatch)
		w.expectHearing(t, "drums", conditions.Unknown, reasonNoMatch, "rack")
		w.router.plug(t, 2, "3-10", synthesizer)
		settle()
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound, keysPort)
		w.expectConnected(t, keysToSynth, keysToBass, bassToSynth)
	})
}

// The bass has its keyboard already, and only the instrument goes.
func TestHearingStaysTrueWithoutAnInstrument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		w.router.unplug(t, 2)
		settle()
		w.expectConnected(t, keysToBass)
		w.expectHearing(t, "drums", conditions.True, reasonPortsFound, keysPort)
	})
}

func TestTheEventsOfHearing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := withBass(t, nil)
		w.runPod(t, "drums")
		w.router.unplug(t, 1)
		settle()
		w.router.plug(t, 1, "3-9", keyboard)
		settle()
		var got []string
		for _, each := range w.api.recorded.About(sequencerKind, "drums") {
			if strings.Contains(each.Message, "spec.hears") {
				got = append(got, each.Type+" "+each.Reason)
			}
		}
		slices.Sort(got)
		expectSame(t, "the Events", got, []string{"Normal PortsFound", "Warning NoMatch"})
	})
}

// expectHearing checks the condition Hearing of a Sequencer.
func (w *world) expectHearing(t *testing.T, name string, status conditions.Status, reason string, words ...string) {
	t.Helper()
	item := stored[sequencerObject](t, w.api, sequencersIn, name)
	got, _ := conditions.Find(item.Status.Conditions, conditionHearing)
	if got.Status != status || got.Reason != reason || got.ObservedGeneration != item.Metadata.Generation {
		t.Errorf("Hearing of %s is %q with the reason %q at generation %d, want %s with %s. The message is %q",
			name, got.Status, got.Reason, got.ObservedGeneration, status, reason, got.Message)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
}
