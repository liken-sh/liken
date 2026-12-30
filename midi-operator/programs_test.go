package main

// What an instrument hears of a Sequencer, and what it keeps when the
// Sequencer goes. Here the matcher's part is written by hand.

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
)

var drumsPort = sequencerPort(stage, "studio", "drums")

// drums is a Sequencer on channel 10 that the matcher placed on stage.
func drums() sequencerObject {
	return sequencerObject{
		Metadata: metadata{Name: "drums", Namespace: "studio"},
		Spec:     sequencerSpec{Image: "drums:1", Clock: "band", Plays: plays{Selector: synthSelector, Channel: 10}, Pattern: "shuffle"},
		Status: sequencerStatus{Node: stage, Port: drumsPort, Destination: synthPort, Patterns: []pattern{
			{Name: "rock", Program: 1}, {Name: "shuffle", Program: 6},
		}},
	}
}

// band with drums, whose program is on the cable 44:0, and the keyboard
// plays the synthesizer too.
func drumming(t *testing.T) (*world, *drav1.Claim) {
	t.Helper()
	w := band(t)
	w.api.put(sequencersIn, "drums", drums())
	w.api.put(connectionsPath, "keys", midiConnection{Metadata: metadata{Name: "keys"}, Status: midiConnectionStatus{From: keysPort, To: synthPort, Node: stage}})
	w.startNode(t, stage, w.router)
	claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
	expectSame(t, "the program's environment", w.mustPrepare(t, claim), []string{
		"MIDI_DEVICE_CLOCK=/dev/snd/midiC7D0", "MIDI_DEVICE_CLOCK_1=/dev/snd/midiC7D0",
		"MIDI_DEVICE_OUT=/dev/snd/midiC7D0", "MIDI_DEVICE_OUT_1=/dev/snd/midiC7D0",
	})
	return w, claim
}

// allocateFor stores the claim that the matcher creates for a Sequencer.
func (w *world) allocateFor(t *testing.T, name string, requests ...string) *drav1.Claim {
	t.Helper()
	claim := w.allocate(name, requests...)
	owner := stored[sequencerObject](t, w.api, sequencersIn, name)
	w.edit(claimsPath, name, func(object map[string]any) {
		meta(object)["annotations"] = map[string]any{channelAnnotation: "10"}
		meta(object)["ownerReferences"] = []any{map[string]any{
			"apiVersion": apiVersion, "kind": sequencerKind, "name": name, "uid": owner.Metadata.UID, "controller": true,
		}}
	})
	return claim
}

// edit changes a stored object as another program would, its status
// included.
func (w *world) edit(collection, name string, change func(map[string]any)) {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	object := clone(w.api.objects[collection][name])
	change(object)
	w.api.store(collection, name, object)
}

func (w *world) setMuted(t *testing.T, muted bool) {
	t.Helper()
	next := stored[sequencerObject](t, w.api, sequencersIn, "drums")
	next.Spec.Muted = muted
	w.api.put(sequencersIn, "drums", next)
	settle()
}

func (w *world) setRestarts(count int) {
	w.edit(sequencersIn, "drums", func(object map[string]any) { object["status"].(map[string]any)["restarts"] = count })
	settle()
}

func (w *world) port(t *testing.T, name string) midiPortStatus {
	t.Helper()
	return stored[midiPort](t, w.api, portsPath, name).Status
}

const (
	drumsToSynth = "44:0 24:0"
	// The Program Change of the pattern shuffle on channel 10, to the
	// program's own cable.
	shuffle = "send c905 44:0"
)

func TestASequencerPlaysThroughItsOwnPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		w.expectConnected(t, keysToSynth, drumsToSynth)
		w.expectDone(t, "connect "+keysToSynth, "connect "+drumsToSynth, shuffle)
		port := w.port(t, drumsPort)
		if port.Sequencer != "drums" || port.SequencerNamespace != "studio" || port.Channel != 10 || !port.HasProgram || port.Muted {
			t.Errorf("the MidiPort is %+v", port)
		}
		if len(port.Connections) != 1 || port.Connections[0] != (portConnection{Port: synthPort, Connected: true}) {
			t.Errorf("the connections are %+v, want the synthesizer", port.Connections)
		}
	})
}

// Somebody holds a chord on the keyboard in each of these cases, and the
// keyboard isn't on channel 10.
func TestTheEndOfASequencerEndsOnlyItsOwnNotes(t *testing.T) {
	cases := []struct {
		name string
		end  func(*testing.T, *world, *drav1.Claim)
		want []string
	}{
		{"its pod ended", func(t *testing.T, w *world, claim *drav1.Claim) { w.unprepare(t, claim) },
			[]string{"disconnect " + drumsToSynth, "silence 24:0 [10]"}},
		{"it was deleted before its pod ended", func(t *testing.T, w *world, claim *drav1.Claim) {
			w.api.remove(sequencersIn, "drums")
			settle()
			w.unprepare(t, claim)
		}, []string{"disconnect " + drumsToSynth, "silence 24:0 [10]"}},
		{"it was muted", func(t *testing.T, w *world, _ *drav1.Claim) { w.setMuted(t, true) },
			[]string{"disconnect " + drumsToSynth, "silence 24:0 [10]"}},
		{"its container ended", func(t *testing.T, w *world, _ *drav1.Claim) { w.setRestarts(1) },
			[]string{"silence 24:0 [10]", shuffle}},
		{"its cables went", func(t *testing.T, w *world, _ *drav1.Claim) {
			w.router.removeCables(t, 7)
			w.router.announce()
			settle()
		}, []string{"silence 24:0 [10]"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, claim := drumming(t)
				w.router.take()
				c.end(t, w, claim)
				w.expectDone(t, c.want...)
			})
		})
	}
}

// A container that ended is silenced once, also after a restart of the
// operator, and a new pod counts from 0 again.
func TestARestartedContainerIsSilencedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		w.setRestarts(2)
		w.router.take()
		w.setRestarts(2)
		w.expectDone(t)
		stop()
		w.startNode(t, stage, w.router)
		settle()
		w.expectDone(t, shuffle)
		w.setRestarts(0)
		w.expectDone(t, shuffle)
		w.setRestarts(1)
		w.expectDone(t, "silence 24:0 [10]", shuffle)
	})
}

// A MidiConnection makes a second instrument hear the drums, and a claim
// lets a recorder hear them. The mute takes the instruments away and
// leaves the recorder.
func TestAMuteWaitsForTheBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		w.mustPrepare(t, w.allocate("recorder", "drums="+drumsDevice()))
		e := w.startEngine(t)
		const drumsToRecorder, clockToDrums = "44:0 45:0", "46:0 44:0"
		w.expectConnected(t, keysToSynth, drumsToSynth, drumsToRecorder, clockToDrums)
		e.play(1)
		e.send(barMarker(2))
		e.sendTicks(48)
		w.router.take()

		w.setMutedWithin(t, true)
		w.expectDone(t)
		if w.port(t, drumsPort).Muted {
			t.Error("the MidiPort is muted before the bar")
		}
		e.sendTicks(48)
		e.send(barMarker(3))
		w.expectDone(t, "disconnect "+drumsToSynth, "silence 24:0 [10]")
		w.expectConnected(t, keysToSynth, drumsToRecorder, clockToDrums)
		if port := w.port(t, drumsPort); !port.Muted || len(port.Connections) != 0 {
			t.Errorf("the MidiPort is %+v, want it muted", port)
		}

		e.sendTicks(20)
		w.router.take()
		w.setMutedWithin(t, false)
		e.sendTicks(76)
		w.expectDone(t)
		e.send(barMarker(4))
		w.expectDone(t, "connect "+drumsToSynth)

		// The song ends before the next bar.
		w.setMutedWithin(t, true)
		e.send([]byte{clockStop})
		w.expectDone(t, "disconnect "+drumsToSynth, "silence 24:0 [10]")
	})
}

func drumsDevice() string { return drumsPort[len(stage)+1:] }

// setMutedWithin changes the spec with no time passing, so that the clock
// doesn't count as gone.
func (w *world) setMutedWithin(t *testing.T, muted bool) {
	t.Helper()
	next := stored[sequencerObject](t, w.api, sequencersIn, "drums")
	next.Spec.Muted = muted
	w.api.put(sequencersIn, "drums", next)
	synctest.Wait()
}

// The operator restarts between the change of the spec and the bar, and
// the drums play on until then.
func TestARestartKeepsAMuteThatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		e := w.startEngine(t)
		e.play(2)
		stop()
		w.router.take()
		next := drums()
		next.Spec.Muted = true
		w.api.put(sequencersIn, "drums", next)
		go func() {
			for range 200 {
				w.router.ticks <- tickOf(e.at)
				time.Sleep(20 * time.Millisecond)
			}
		}()
		w.startNode(t, stage, w.router)
		w.expectConnected(t, drumsToSynth, "45:0 44:0")
		w.expectDone(t, shuffle)
		e.send(barMarker(3))
		w.expectConnected(t, "45:0 44:0")
		time.Sleep(4 * time.Second)
	})
}

// Each bar selects the pattern again, for a program that just started.
func TestAPatternIsSelectedAtOnceAndInEachBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		e := w.startEngine(t)
		w.router.take()
		next := stored[sequencerObject](t, w.api, sequencersIn, "drums")
		next.Spec.Pattern = "rock"
		w.api.put(sequencersIn, "drums", next)
		settle()
		w.expectDone(t, "send c900 44:0")
		e.play(1)
		e.send(barMarker(2))
		e.sendTicks(11)
		w.expectDone(t, "send c900 44:0")
		e.sendTicks(1)
		w.expectDone(t, "send c900 44:0")
		next.Spec.Pattern = "polka"
		w.api.put(sequencersIn, "drums", next)
		e.sendTicks(84)
		e.play(1)
		w.expectDone(t)
	})
}

// The kernel refuses to end a connection. The status keeps it under the
// name of the Sequencer's port, and not under the cable's.
func TestAConnectionThatStaysKeepsItsName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		w.router.setStuck(true)
		w.setMuted(t, true)
		if got := w.port(t, drumsPort).Connections; len(got) != 1 || got[0] != (portConnection{Port: synthPort, Connected: true}) {
			t.Errorf("the connections are %+v, want the one that the router kept", got)
		}
		w.router.setStuck(false)
		time.Sleep(nodeRetry)
		settle()
		if got := w.port(t, drumsPort).Connections; len(got) != 0 {
			t.Errorf("the connections are %+v, want none", got)
		}
	})
}

// The cable of a Sequencer goes while the operator is down. The last
// pod's report has only the name of its port, and with the claim's file
// or without it, the operator ends the notes that it left.
func TestACableThatWentDuringARestartLeavesNoNote(t *testing.T) {
	cases := []struct {
		name string
		lose func(*testing.T, *world, *drav1.Claim)
		want []string
	}{
		{"with the claim's file", func(*testing.T, *world, *drav1.Claim) {}, []string{"silence 24:0 [10]"}},
		{"without it", func(t *testing.T, w *world, claim *drav1.Claim) { must(t, removeHolds(w.router.cdi(), claim.Uid)) }, []string{"silence 24:0 [10]"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				w.api.put(sequencersIn, "drums", drums())
				stop := w.startNode(t, stage, w.router)
				claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
				w.mustPrepare(t, claim)
				stop()
				w.router.take()
				w.router.removeCables(t, 7)
				c.lose(t, w, claim)
				w.startNode(t, stage, w.router)
				settle()
				w.expectDone(t, c.want...)
			})
		})
	}
}

// The instrument checks take the instrument's time, and this one plays.
func TestAnInstrumentIsNotCheckedWhileASequencerPlaysIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 0)
		w := j.w
		w.router.addCables(t, 5, 4)
		w.router.addCables(t, 7, 4)
		w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Status: midiClockStatus{Node: stage}})
		w.api.put(sequencersIn, "drums", drums())
		j.start(t)
		w.runPod(t, "drums")
		e := w.startEngine(t)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		before := len(j.sent)
		e.play(100)
		if got := len(j.sent) - before; got != 0 {
			t.Errorf("the instrument got %d requests in %d bars, want none", got, 100)
		}
		e.send([]byte{clockStop})
		time.Sleep(3 * quietCable)
		synctest.Wait()
		if len(j.sent) == before {
			t.Error("the checks didn't come back after the song")
		}
	})
}

// Somebody deletes a muted Sequencer, or names a clock that isn't there.
// Its program plays until the kubelet has ended the pod.
func TestAMuteLastsUntilTheProgramEnds(t *testing.T) {
	cases := map[string]func(*world){
		"deleted": func(w *world) { w.api.remove(sequencersIn, "drums") },
		"without a machine": func(w *world) {
			w.edit(sequencersIn, "drums", func(object map[string]any) { delete(object["status"].(map[string]any), "node") })
		},
	}
	for name, leave := range cases {
		for _, away := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, with the node pod away: %t", name, away), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := band(t)
					w.api.put(sequencersIn, "drums", drums())
					stop := w.startNode(t, stage, w.router)
					claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
					w.mustPrepare(t, claim)
					w.setMuted(t, true)
					if away {
						stop()
					}
					w.router.take()
					leave(w)
					if away {
						w.startNode(t, stage, w.router)
					}
					settle()
					w.expectDone(t)
					w.unprepare(t, claim)
				})
			})
		}
	}
}

// A sender that knows only Start sends no Bar Marker, and a bar of a slow
// clock is long.
func TestAMuteWaitsNoLongerThanFourSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		e := w.startEngine(t)
		e.send([]byte{clockStart})
		e.sendTicks(96)
		w.router.take()
		w.setMutedWithin(t, true)
		e.sendTicks(48 * 3)
		w.expectDone(t)
		e.sendTicks(49)
		w.expectDone(t, "disconnect "+drumsToSynth, "silence 24:0 [10]")
		w.setMutedWithin(t, false)
		e.sendTicks(48*4 + 1)
		w.expectDone(t, "connect "+drumsToSynth)
	})
}
