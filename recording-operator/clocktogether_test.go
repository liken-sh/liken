package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// The page, the operator, and the conductor's follow-clock together: a key starts the
// clock, and the page shows the bar that the conductor plays.
func TestAKeyStartsTheConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.addPhone()
			w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
			w.api.put(midiClocksKind, midiClockNamed(clockName))
			w.api.put(recordersKind, practice(clocking))
			w.api.put(sequencersKind, drumsObject(clockName))
		})
		wait(second)
		r.startConductor(t)
		r.followClock(t)
		wait(3 * second)
		if got := r.world.recorder(t).Status.ConductorAddress; got == "" {
			t.Fatal("the Recorder has no address of the conductor")
		}
		r.types("j")
		wait(300 * time.Millisecond)
		clock := r.picture(t).Page.Clock
		if clock == nil || clock.Beat == 0 {
			t.Fatalf("after J the page has %+v, and the Recorder %+v", clock, r.world.recorder(t).Status.Clock)
		}
		wait(second)
		r.types("j")
		wait(second)
		if got := r.picture(t).Page.Clock; got == nil || got.Place != "last bar" {
			t.Errorf("after the second J the page has %+v", got)
		}
	})
}

// Somebody turned the mixer off while the drums played, and turns it on the next day.
// The conductor's pod is new, and the startAt of last night is still in the spec.
// Nobody pressed J today.
func TestNobodyIsToldOfTheStartOfLastNight(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.addPhone()
			w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
			w.api.put(midiClocksKind, midiClockNamed(clockName))
			w.api.put(recordersKind, practice(clocking))
			w.api.put(sequencersKind, drumsObject(clockName))
		})
		wait(second)
		r.startConductor(t)
		stop := r.followClock(t)
		wait(3 * second)
		r.types("j")
		wait(second)
		conductor := r.recorders.conductor
		conductor.change(func() {
			conductor.state = conductorState{State: conductorStopped, Run: r.clock(t).StartAt, Reason: "SinkLost", Message: "The Sink is gone"}
		})
		wait(time.Minute)
		// The pod goes, and with it the connections to its follow-clock.
		stop()
		r.recorders.server.SetDown(true)
		conductor.restart()
		r.recorders.server.SetDown(false)
		r.followClock(t)
		for after := range 60 {
			wait(second)
			if got := r.picture(t).Message; got != "" {
				t.Fatalf("nobody pressed a key, and %d seconds after the conductor began, the screen says %q", after+1, got)
			}
		}
	})
}

// J twice within a moment, with the real operator and follow-clock.
func TestAQuickPairOfJStartsTheConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.addPhone()
			w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
			w.api.put(midiClocksKind, midiClockNamed(clockName))
			w.api.put(recordersKind, practice(clocking))
			w.api.put(sequencersKind, drumsObject(clockName))
		})
		wait(second)
		r.startConductor(t)
		r.followClock(t)
		wait(3 * second)
		r.types("j")
		wait(150 * time.Millisecond)
		r.types("j")
		wait(second)
		if r.clock(t).StartAt == "" {
			t.Error("the second press of a quick pair stopped the clock")
		}
	})
}
