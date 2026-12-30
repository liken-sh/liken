package main

// What the followers of a clock hear, and what the cluster hears of it.

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	bandSource      = "clock-band-source"
	bandDestination = "clock-band-destination"
	bandPort        = "stage-clock-band-source"
)

// band returns a machine with two cards of cables and the MidiClock band.
// The first card is 5, and the second is 7.
func band(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.router.addCables(t, 5, 4)
	w.router.addCables(t, 7, 4)
	w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}, Status: midiClockStatus{Node: stage}})
	return w
}

func (w *world) clock(t *testing.T) midiClockStatus {
	t.Helper()
	return stored[midiClock](t, w.api, clocksPath, "band").Status
}

// engine is the program that sends the clock, at 120 quarter notes a
// minute in 4/4.
type engine struct {
	w     *world
	claim *drav1.Claim
	at    sequencer.Address
	bar   int
}

func (w *world) startEngine(t *testing.T) *engine {
	t.Helper()
	claim := w.allocate("engine", "clock="+bandDestination)
	var card, device int
	_, err := fmt.Sscanf(w.mustPrepare(t, claim)[0], "MIDI_DEVICE_CLOCK=/dev/snd/midiC%dD%d", &card, &device)
	must(t, err)
	return &engine{w: w, claim: claim, at: cableAt(card, device)}
}

func tickOf(from sequencer.Address) sequencer.Tick {
	return sequencer.Tick{From: from, Data: []byte{timingClock}, At: time.Now()}
}

func (e *engine) send(messages ...[]byte) {
	for _, message := range messages {
		e.w.router.ticks <- sequencer.Tick{From: e.at, Data: message, At: time.Now()}
	}
	synctest.Wait()
}

func (e *engine) sendTicks(count int) {
	for range count {
		e.send([]byte{timingClock})
		time.Sleep(time.Minute / 120 / ticksPerNote)
	}
	synctest.Wait()
}

func (e *engine) play(bars int) {
	if e.bar == 0 {
		e.send([]byte{clockStart})
	}
	for range bars {
		e.bar++
		e.send(timeSignature(meter{4, 4}), barMarker(e.bar))
		e.sendTicks(4 * ticksPerNote)
	}
}

// follow claims the clock's output for a pod.
func (w *world) follow(t *testing.T, name string) *drav1.Claim {
	t.Helper()
	claim := w.allocate(name, "clock="+bandSource)
	w.mustPrepare(t, claim)
	return claim
}

// Five minutes have 28,800 ticks, and only what a person would notice is
// written.
func TestAClockWritesOnlyWhatChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.startNode(t, stage, w.router)
		w.follow(t, "click")
		e := w.startEngine(t)
		if got := w.clock(t); got.Running || got.Followers != 1 {
			t.Errorf("before the start, the status is %+v, want one follower", got)
		}
		e.play(2)
		want := midiClockStatus{Node: stage, Running: true, QuarterNotesPerMinute: 120, meter: meter{4, 4}, Followers: 1}
		if got := w.clock(t); got.Running != want.Running || got.QuarterNotesPerMinute != 120 || got.meter != want.meter || got.Followers != 1 {
			t.Errorf("the status is %+v, want %+v", got, want)
		}
		writes := w.api.writeCount()
		e.play(150)
		if got := w.api.writeCount() - writes; got != 0 {
			t.Errorf("five minutes wrote %d times, want none", got)
		}
		e.send([]byte{clockStop})
		settle()
		if got := w.clock(t); got.Running || got.QuarterNotesPerMinute != 120 || w.api.writeCount()-writes != 1 {
			t.Errorf("after the end, the status is %+v with %d writes, want one", got, w.api.writeCount()-writes)
		}
	})
}

// A follower waits for the clock, whichever of the two comes first, and
// the end of the program sends Stop and cuts no note.
func TestAFollowerOutlivesTheProgramThatSends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.startNode(t, stage, w.router)
		w.follow(t, "click")
		w.expectConnected(t)
		e := w.startEngine(t)
		w.expectConnected(t, "45:0 44:0")
		if port := stored[midiPort](t, w.api, portsPath, bandPort).Status; !port.HasProgram || port.Clock != "band" || port.Direction != source {
			t.Errorf("the MidiPort is %+v, want one with a program", port)
		}
		w.router.take()
		w.unprepare(t, e.claim)
		w.expectDone(t, "disconnect 45:0 44:0", "send fc 44:0")
		if port := stored[midiPort](t, w.api, portsPath, bandPort).Status; port.HasProgram {
			t.Error("the MidiPort still has a program")
		}
		w.startEngine(t)
		w.expectConnected(t, "45:0 44:0")
	})
}

// Nobody can start a second sender, and the hint says what to change when
// a machine has one card.
func TestAClockHasOneSenderOnTheSecondCard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.router.removeCables(t, 7)
		w.startNode(t, stage, w.router)
		_, _, refused := w.prepare(t, w.allocate("engine", "clock="+bandDestination))
		if !strings.Contains(refused, `snd_virmidi.enable to "1,1"`) || !strings.Contains(refused, "not on the first card") {
			t.Errorf("the claim got %q, want a hint to add a card", refused)
		}
		for _, name := range []string{"a", "b", "c", "d"} {
			w.mustPrepare(t, w.allocate(name, "in="+keysDevice))
		}
	})
}

func TestTheDevicesOfAClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocate("recorder", "in="+keysDevice))
		w.follow(t, "click")
		free := map[string]int64{}
		shared := map[string]bool{}
		for _, device := range w.devices(t) {
			free[device.Name] = *device.Attributes[freeCablesAttribute].IntValue
			shared[device.Name] = device.AllowMultipleAllocations != nil && *device.AllowMultipleAllocations
		}
		if free[bandSource] != 3 || free[bandDestination] != 3 || free[keysDevice] != 6 {
			t.Errorf("the free cables are %v, want 3 for the clock and 6 for the keyboard", free)
		}
		if !shared[bandSource] || shared[bandDestination] {
			t.Errorf("shared is %v, want only one claim to send the clock", shared)
		}
		w.api.remove(clocksPath, "band")
		settle()
		expectSame(t, "the MidiPorts", w.api.names(portsPath), []string{"stage-usb-09e8-0049-3-9-port-1-destination", keysPort, synthPort, returnPortName})
	})
}

// A program that is killed sends no Stop.
func TestTheFollowersOfAClockThatFallsSilentHearStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.startNode(t, stage, w.router)
		w.follow(t, "click")
		e := w.startEngine(t)
		e.play(1)
		w.router.take()
		time.Sleep(clockGone - 100*time.Millisecond)
		synctest.Wait()
		w.expectDone(t)
		settle()
		w.expectDone(t, "send fc 44:0")
		if w.clock(t).Running {
			t.Error("the status says that the clock runs")
		}
		e.play(1)
		settle()
		w.expectDone(t, "send fc 44:0")
	})
}

func TestARestartInterruptsNoClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		stop := w.startNode(t, stage, w.router)
		w.follow(t, "click")
		e := w.startEngine(t)
		e.play(2)
		stop()
		w.router.take()
		writes := w.api.writeCount()

		playing := make(chan struct{})
		go func() {
			defer close(playing)
			for range 1000 {
				w.router.ticks <- tickOf(e.at)
				time.Sleep(time.Minute / 120 / ticksPerNote)
			}
		}()
		w.startNode(t, stage, w.router)
		<-playing
		w.expectDone(t)
		w.expectConnected(t, "45:0 44:0")
		if got := w.clock(t); !got.Running || w.api.writeCount() != writes {
			t.Errorf("after the restart, the status is %+v with %d writes, want none", got, w.api.writeCount()-writes)
		}
	})
}

// The router takes most of a second for one message, and the ticks of that
// time wait in the channel.
func TestAClockWhoseTicksWaitIsNotGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		e := w.startEngine(t)
		e.play(1)
		w.router.setSlow(900 * time.Millisecond)
		w.router.take()
		go func() {
			for range 4 {
				w.router.ticks <- sequencer.Tick{From: e.at, Data: barMarker(2), At: time.Now()}
				for range 4 * ticksPerNote {
					w.router.ticks <- tickOf(e.at)
					time.Sleep(time.Minute / 120 / ticksPerNote)
				}
			}
		}()
		time.Sleep(8 * time.Second)
		w.expectDone(t, shuffle, shuffle, shuffle, shuffle)
	})
}

// The whole pod stood still, and the kernel kept the ticks meanwhile. The
// router reads them a moment after the timer.
func TestAPodThatStoodStillSendsNoStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		e := w.startEngine(t)
		e.play(1)
		w.router.take()
		time.Sleep(clockGone + secondLook/2)
		e.sendTicks(48)
		w.expectDone(t)
		if !w.clock(t).Running {
			t.Error("the clock counts as stopped")
		}
		time.Sleep(clockGone + 2*secondLook)
		synctest.Wait()
		w.expectDone(t, "send fc 44:0")
	})
}

// The conductor of recording-operator sends each tick that is less than half a
// second late, and it carries on after that with no new Start.
func TestATickThatIsHalfASecondLateIsNotTooLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		e := w.startEngine(t)
		e.play(1) // It ends when the next tick is due.
		w.router.take()
		time.Sleep(clockGone - time.Millisecond)
		e.sendTicks(48)
		w.expectDone(t)
		if !w.clock(t).Running {
			t.Error("the clock counts as stopped")
		}
	})
}

// Two claims can have been prepared in either order of their UIDs.
func TestTheNewestSenderWinsWhateverItsUID(t *testing.T) {
	at := time.Now()
	sender := func(device int, prepared time.Time) []hold {
		return []hold{{Request: clockRequest, Cable: cable{7, device}, Prepared: prepared,
			Port: midiPort{Status: midiPortStatus{Direction: destination, Clock: "band"}}}}
	}
	for older, newer := range map[string]string{"a": "z", "z": "a"} {
		holds := map[string][]hold{older: sender(0, at), newer: sender(1, at.Add(time.Minute))}
		if got := wiringOf(stage, holds, nil).senders[bandPort]; got != (cable{7, 1}).end() {
			t.Errorf("with the UID %s, %q has the clock, want the newest one", newer, got)
		}
	}
}

// Somebody deleted the first sender's pod with --force, so the kubelet
// hasn't released its claim when the next one gets the device.
func TestTheNewestOfTwoSendersHasTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		w.startEngine(t)
		time.Sleep(time.Minute)
		second := w.allocate("second", "clock="+bandDestination)
		w.mustPrepare(t, second)
		settle()
		const fromFirst, fromSecond = "45:0 44:0", "46:0 44:0"
		w.expectConnected(t, drumsToSynth, fromSecond)
		w.router.take()
		for range 20 {
			w.router.announce()
			settle()
		}
		w.expectDone(t)
		stop()
		w.startNode(t, stage, w.router)
		w.expectDone(t, shuffle)
		w.unprepare(t, second)
		settle()
		w.expectConnected(t, drumsToSynth, fromFirst)
	})
}
