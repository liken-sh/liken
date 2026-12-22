package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// poweredDome is readyWorld with a Switch of the observatory that powers
// the dome.
func poweredDome(t *testing.T) *world {
	t.Helper()
	w := startWorld(t)
	w.put(observatory.SwitchKind, "lab", map[string]any{"observatory": "lab", "driver": map[string]any{"name": "indi_simulator_io"}})
	w.powerFrom(observatory.DomeKind, "lab", "lab", 1)
	w.readyTogether("east-tonight")
	return w
}

// afterDeactivation ends east-tonight, and does what a person or the
// hardware does to the dome between the Deactivation step and StopSite.
func (w *world) afterDeactivation(what func()) {
	w.t.Helper()
	w.indi.slowShim(10 * time.Second)
	w.endIn("east-tonight", "east", time.Minute)
	w.until(20*time.Minute, "the telescope's drivers do not stop", func() bool {
		r, _ := w.reservation("east-tonight")
		s := findStep(r.Status.Steps, observatory.StepStopDevices)
		return s != nil && s.State == observatory.StepRunning
	})
	what()
}

// openDome opens the dome from another client, such as KStars.
func (w *world) openDome() {
	w.t.Helper()
	w.indi.ask(site, dome, domePark, "PARK=Off", "UNPARK=On")
	if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
		w.t.Fatalf("DOME_PARK = %q after another client opened the dome, want %q", got, "Ok UNPARK")
	}
}

// lastDomePark returns the last change of DOME_PARK that anybody sent.
func (w *world) lastDomePark() string {
	last := ""
	for _, change := range w.indi.changes() {
		if strings.HasPrefix(change, site+" "+dome+"."+domePark+" ") {
			last = change
		}
	}
	return last
}

// wantDomePower checks whether the dome's output was switched off.
func (w *world) wantDomePower(on bool) {
	w.t.Helper()
	if off := w.indi.sentBefore(labOutput("1", "ON"), labOutput("1", "OFF")); off == on {
		w.t.Errorf("the dome's output was switched off = %t, want %t", off, !on)
	}
}

// A person opens the dome after the Deactivation step parked it.
// StopSite closes it before it switches the power off.
func TestStopSiteParksADomeThatSomebodyOpened(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.afterDeactivation(w.openDome)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		if got := w.lastDomePark(); !strings.Contains(got+" ", " PARK=On ") {
			t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
		}
		w.wantDomePower(false)
	})
}

// When StopSite can't close the dome, the dome keeps its power, so a
// person can close it. The retry sends the park again, also from a new
// operator.
func TestStopSiteKeepsThePowerOfADomeThatDoesNotPark(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		fault, repair func(*world)
		want          string
		between       func(*world)
	}{
		{"it refuses", func(w *world) { w.openDome(); w.indi.refuse(dome, domePark) }, func(w *world) { w.indi.accept(dome, domePark) },
			"Dome lab is unparked", func(*world) {}},
		{"it refuses and the operator restarts", func(w *world) { w.openDome(); w.indi.refuse(dome, domePark) }, func(w *world) { w.indi.accept(dome, domePark) },
			"Dome lab is unparked", func(w *world) { w.restart() }},
		{"it does not answer", func(w *world) {
			w.openDome()
			w.indi.ask(site, dome, "CONNECTION", "CONNECT=Off", "DISCONNECT=On")
			w.indi.hold(dome, "CONNECTION")
		}, func(w *world) { w.indi.release(dome, "CONNECTION") }, "Dome lab does not answer", func(*world) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := poweredDome(t)
				w.afterDeactivation(func() { c.fault(w) })
				time.Sleep(time.Hour)
				synctest.Wait()
				w.wantFailed("east-tonight", observatory.StepStopSite, c.want)
				w.wantDomePower(true)
				c.between(w)
				c.repair(w)
				w.settle()
				w.retry("east-tonight")
				w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
				w.wantDomePower(false)
			})
		})
	}
}

// eastRemovedDuringTheDomesPark ends both reservations. The dome is on
// its way to its park when a person removes east-tonight, finalizer and
// all, while west-tonight waits to stop the observatory.
func eastRemovedDuringTheDomesPark(t *testing.T) *world {
	t.Helper()
	// East's dust cap closes last, so east's deactivation parks the dome.
	w := eastHeldInDeactivation(t)
	w.indi.move(dome, domePark)
	w.closeEastCap()
	w.until(20*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
	w.settle()
	w.vanish("east-tonight")
	return w
}

// The dome's park stopped short after the reservation that sent it was
// removed. A person may have stopped it, so StopSite does not send the
// park again. It fails, and the observatory stays up.
func TestStopSiteDoesNotRepeatAParkThatStoppedShort(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := eastRemovedDuringTheDomesPark(t)
		parks := w.indi.count(site, dome+"."+domePark)
		w.indi.report(dome, domePark, "PARK", "Off")
		w.indi.report(dome, domePark, "UNPARK", "On")
		w.indi.setState(site, dome, domePark, "Alert")
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count(site, dome+"."+domePark); n != parks {
			t.Errorf("the park was sent %d times after it stopped short, want none", n-parks)
		}
		w.wantFailed("west-tonight", observatory.StepStopSite, "Dome lab is unparked")
	})
}

// The dome's park goes on after the reservation that sent it was removed.
// StopSite waits for it.
func TestStopSiteWaitsForTheParkOfARemovedReservation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := eastRemovedDuringTheDomesPark(t)
		parks := w.indi.count(site, dome+"."+domePark)
		time.Sleep(time.Minute)
		w.indi.setState(site, dome, domePark, "Ok")
		w.phase("west-tonight", observatory.ReservationReleased, 10*time.Minute)
		if n := w.indi.count(site, dome+"."+domePark); n != parks {
			t.Errorf("the park was sent %d times more, want none", n-parks)
		}
	})
}

// A person removes a reservation, finalizer and all, before its mount
// parked. The operator stops the mount's driver, so the mount is silent.
// It keeps the dome open until a session parks it.
func TestAMountWhoseReservationWasRemovedKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.vanish("east-tonight")
		w.until(10*time.Minute, "the mount's pod is still there", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return !exists
		})
		w.endIn("west-tonight", "west", time.Minute)
		w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
			t.Errorf("DOME_PARK = %q over a mount that nobody parked, want %q", got, "Alert UNPARK")
		}

		w.reserve("east-later", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-later", observatory.ReservationReady, 15*time.Minute)
		w.endIn("east-later", "east", time.Minute)
		w.phase("east-later", observatory.ReservationReleased, 30*time.Minute)
		w.retry("west-tonight")
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
		if got := w.lastDomePark(); !strings.Contains(got+" ", " PARK=On ") {
			t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
		}
	})
}

// The operator restarts after StopSite disconnected the dome. The new
// operator goes on, and does not wait for a dome without power.
func TestANewOperatorGoesOnWithStopSite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.holdPod("lab-observatory")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the dome keeps its power", func() bool {
			return w.indi.sentBefore(labOutput("1", "ON"), labOutput("1", "OFF"))
		})
		w.settle()
		w.halt()
		if r, _ := w.reservation("east-tonight"); stepOf(r, observatory.StepStopSite).State != observatory.StepRunning {
			t.Fatalf("StopSite is %+v at the restart, want it Running", stepOf(r, observatory.StepStopSite))
		}
		w.indi.hold(dome, "CONNECTION")
		w.start()
		time.Sleep(time.Minute)
		w.releasePod("lab-observatory")
		w.phase("east-tonight", observatory.ReservationReleased, 2*time.Minute)
	})
}

// stopSiteFailsAfterThePower ends a session whose StopSite step fails on
// output 2 of the Switch, after it was done with the dome's output 1.
// before runs once the Deactivation step has parked the dome.
func stopSiteFailsAfterThePower(t *testing.T, before func(*world)) *world {
	t.Helper()
	// Telescope west has no Switch of its own, so the fake's refusal
	// reaches only the observatory's.
	w := startWorld(t)
	w.put(observatory.SwitchKind, "lab", map[string]any{"observatory": "lab", "driver": map[string]any{"name": "indi_simulator_io"}})
	w.powerFrom(observatory.DomeKind, "lab", "lab", 1)
	w.powerFrom(observatory.WeatherStationKind, "lab", "lab", 2)
	w.readyTogether("west-tonight")
	w.indi.refuse("Simulator IO", "DIGITAL_OUTPUT_2")
	w.indi.slowShim(10 * time.Second)
	w.endIn("west-tonight", "west", time.Minute)
	w.until(20*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
	before(w)
	w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
	w.wantFailed("west-tonight", observatory.StepStopSite, "DIGITAL_OUTPUT_2")
	return w
}

// The retry of a StopSite step gets the dome's output back but not output
// 2, finds the dome open, and can't close it. The dome closes in the rain
// all the same.
func TestTheDomeClosesInTheRainAfterARetryThatFoundItOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := stopSiteFailsAfterThePower(t, func(*world) {})
		w.indi.preset(dome, domePark, "UNPARK")
		w.indi.refuse(dome, domePark)
		w.retry("west-tonight")
		time.Sleep(30 * time.Minute)
		w.wantFailed("west-tonight", observatory.StepStopSite, "Dome lab")
		w.indi.accept(dome, domePark)
		w.weather("Alert")
		w.domeIs(5*time.Minute, "Ok PARK")
	})
}

// StopSite switched the dome's output off and failed after that. The
// retry looks at the dome again, so it switches the output on first. A
// dome without power does not connect.
func TestStopSiteTriedAgainGivesTheDomeItsPowerBack(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		between func(*world)
	}{
		{"the same operator", func(*world) {}},
		{"a new operator", func(w *world) { w.restart() }},
		{"a retry that could not switch it on", func(w *world) {
			w.indi.refuse("Simulator IO", "DIGITAL_OUTPUT_1")
			w.indi.refuse(dome, "CONNECTION")
			w.retry("west-tonight")
			time.Sleep(30 * time.Minute)
			w.wantFailed("west-tonight", observatory.StepStopSite, "Dome lab")
			w.indi.accept("Simulator IO", "DIGITAL_OUTPUT_1")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := stopSiteFailsAfterThePower(t, func(*world) {})
				w.wantDomePower(false)
				c.between(w)
				on := w.domeSwitchedOn()
				w.indi.refuse(dome, "CONNECTION")
				w.indi.accept("Simulator IO", "DIGITAL_OUTPUT_2")
				w.retry("west-tonight")
				w.until(5*time.Minute, "the dome does not get its power back", func() bool { return w.domeSwitchedOn() > on })
				w.indi.accept(dome, "CONNECTION")
				w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
				if got := w.lastSent(site, "Simulator IO", "DIGITAL_OUTPUT_1"); got != " OFF=On ON=Off" {
					t.Errorf("the last change of the dome's output is %q, want it off", got)
				}
			})
		})
	}
}

// A person switched the dome off, perhaps to work on it. Neither the
// first try of StopSite nor a retry switches it on.
func TestStopSiteLeavesADomeOffThatAPersonSwitchedOff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := 0
		w := stopSiteFailsAfterThePower(t, func(w *world) {
			w.indi.ask(site, "Simulator IO", "DIGITAL_OUTPUT_1", "OFF=On", "ON=Off")
			on = w.domeSwitchedOn()
		})
		if n := w.domeSwitchedOn() - on; n != 0 {
			t.Errorf("the first try switched the dome on %d times, want none", n)
		}
		w.indi.accept("Simulator IO", "DIGITAL_OUTPUT_2")
		w.retry("west-tonight")
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
		if n := w.domeSwitchedOn() - on; n != 0 {
			t.Errorf("the retry switched the dome on %d times, want none", n)
		}
	})
}

// A person uses the dome's output between two tries of StopSite, which
// switched it off itself. The step ends with the dome closed and its output
// off, whatever the person left it at.
func TestStopSiteTriedAgainAfterAPersonUsedTheOutput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		members [][]string
	}{
		{"switched on", [][]string{{"OFF=Off", "ON=On"}}},
		{"switched on and off again", [][]string{{"OFF=Off", "ON=On"}, {"OFF=On", "ON=Off"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := stopSiteFailsAfterThePower(t, func(*world) {})
				w.wantDomePower(false)
				for _, members := range c.members {
					w.indi.ask(site, "Simulator IO", "DIGITAL_OUTPUT_1", members...)
					w.settle()
				}
				w.indi.accept("Simulator IO", "DIGITAL_OUTPUT_2")
				w.retry("west-tonight")
				w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
				if got := w.lastSent(site, "Simulator IO", "DIGITAL_OUTPUT_1"); got != " OFF=On ON=Off" {
					t.Errorf("the last change of the dome's output is %q, want it off", got)
				}
				if got := w.lastDomePark(); !strings.Contains(got+" ", " PARK=On ") {
					t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
				}
			})
		})
	}
}

// domeSwitchedOn returns how often anybody switched the dome's output on.
func (w *world) domeSwitchedOn() int {
	n := 0
	for _, change := range w.indi.changes() {
		if change == labOutput("1", "ON") {
			n++
		}
	}
	return n
}

// The Switch does not answer after its outputs are off. Its driver stops
// anyway.
func TestStopSiteEndsWithoutASwitchThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.put(observatory.SwitchKind, "lab", map[string]any{"observatory": "lab", "driver": map[string]any{"name": "indi_simulator_io"}})
		w.powerFrom(observatory.DomeKind, "lab", "lab", 1)
		w.readyTogether("west-tonight")
		w.indi.hold("Simulator IO", "CONNECTION")
		w.endIn("west-tonight", "west", time.Minute)
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// The server's pod does not stop in time, so StopSite fails after the
// Switch was disconnected. The retry connects the Switch again, and that
// alone switches nothing on that a person switched off.
func TestStopSiteTriedAgainAfterTheSwitchWasDisconnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.holdPod("lab-observatory")
		on := 0
		w.afterDeactivation(func() {
			w.indi.ask(site, "Simulator IO", "DIGITAL_OUTPUT_1", "OFF=On", "ON=Off")
			on = w.domeSwitchedOn()
		})
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.releasePod("lab-observatory")
		w.settle()
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		if n := w.domeSwitchedOn() - on; n != 0 {
			t.Errorf("the dome was switched on %d times, want none", n)
		}
	})
}

// A retry gave the dome its power back and then failed, because the dome
// refused to close. A person switches the dome off after that, and the
// next retry leaves it off.
func TestStopSiteForgetsTheOutputsThatARetrySwitchedOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := stopSiteFailsAfterThePower(t, func(*world) {})
		// StopSite disconnected the dome, so the dome is open when the
		// retry connects it.
		w.indi.preset(dome, domePark, "UNPARK")
		w.indi.refuse(dome, domePark)
		w.retry("west-tonight")
		time.Sleep(30 * time.Minute)
		w.wantFailed("west-tonight", observatory.StepStopSite, "Dome lab is unparked")
		w.indi.ask(site, "Simulator IO", "DIGITAL_OUTPUT_1", "OFF=On", "ON=Off")
		on := w.domeSwitchedOn()
		w.indi.accept("Simulator IO", "DIGITAL_OUTPUT_2")
		w.indi.accept(dome, domePark)
		w.retry("west-tonight")
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
		if n := w.domeSwitchedOn() - on; n != 0 {
			t.Errorf("the dome was switched on %d times, want none", n)
		}
	})
}
