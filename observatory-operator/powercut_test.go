package main

// Tests of a telescope whose machine loses its power in the rain. The
// INDI server and the TCP connections can outlast the driver for minutes.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The machine of a mount that tracks loses its power, and it rains. No
// park was sent, so nothing stopped. When the machine is back, the mount
// parks at once and the dome closes with no help from a person.
func TestAMountThatLostItsPowerParksWhenItIsBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.api.holdPending("east-mount")
		w.api.deleteNamed(podsCollection, "east-mount")
		time.Sleep(time.Minute)
		w.weather("Alert")
		time.Sleep(time.Hour)
		w.api.setPodReady("east-mount")
		w.until(20*time.Second, "the mount does not park and the dome does not close", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
		})
		if got := w.moveStopped(observatory.MountKind, "east"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop, because no move was sent", got)
		}
	})
}

// The park goes out while the machine is already gone, and no driver
// answers it. The mount never began to move, so when its driver is back
// where it was, the operator sends the park again.
func TestAParkThatNoDriverAnsweredIsSentAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		away time.Duration
		// back has the pods that start again with the power.
		back []string
	}{
		{"the driver was gone", 3 * time.Minute, []string{"east-mount"}},
		{"the server and the driver were gone", 3 * time.Minute, []string{"east-telescope", "east-mount"}},
		{"the driver was gone for longer than the timeout of the park", time.Hour, []string{"east-mount"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				before := w.indi.count("east-telescope", scope+"."+mountPark)
				w.indi.hold(scope, mountPark)
				w.weather("Alert")
				time.Sleep(c.away)
				sent := w.indi.count("east-telescope", scope+"."+mountPark)
				if n := sent - before; n != 1 {
					t.Errorf("the mount got %d changes on a connection that nobody answers, want one, because the second could stop what the first starts", n)
				}
				w.indi.release(scope, mountPark)
				for _, pod := range c.back {
					w.api.deleteNamed(podsCollection, pod)
				}
				w.until(30*time.Second, "the mount does not park and the dome does not close", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
				})
				if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 1 {
					t.Errorf("the mount got %d changes once it was back, want one", n)
				}
				if got := w.moveStopped(observatory.MountKind, "east"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop, because the mount never began to move", got)
				}
			})
		})
	}
}

// The dome's driver answers the unpark only after the activation has
// given up, and it rains by then. The dome opens first, because a second
// change could stop it halfway, and closes after that.
func TestALateOpeningIsClosedInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.hold(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		w.weather("Alert")
		time.Sleep(time.Minute)
		sent := w.indi.count(site, dome+"."+domePark)
		w.indi.release(dome, domePark)
		w.indi.reports(site, dome, domePark, "UNPARK", "Busy")
		time.Sleep(time.Minute)
		if n := w.indi.count(site, dome+"."+domePark) - sent; n != 0 {
			t.Errorf("the dome got %d changes while it opened, want none", n)
		}
		w.indi.setState(site, dome, domePark, "Ok")
		w.domeIs(time.Minute, "Ok PARK")
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop: every move arrived", got)
		}
	})
}

// The driver never answered the unpark, and it comes back with the dome
// parked, as it was. Nothing stopped, and nothing has to close.
func TestAnOpeningThatNoDriverAnsweredIsNoStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.hold(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		w.weather("Alert")
		time.Sleep(time.Minute)
		w.indi.release(dome, domePark)
		w.api.recreate("lab-dome")
		time.Sleep(time.Hour)
		w.settle()
		run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") || run.State != observatory.StepDone {
			t.Errorf("MoveStopped = %q and the dome's park is %s %q, want no stop and Done", got, run.State, run.Summary)
		}
	})
}

// The dome began to open after all, and a person stopped it halfway. It
// stays there, also in the rain.
func TestALateOpeningThatAPersonStoppedStays(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		stops func(*world)
	}{
		{"after the driver answered", func(w *world) {
			w.indi.reports(site, dome, domePark, "UNPARK", "Busy")
			time.Sleep(time.Second)
			w.stopHalfway(site, dome, domePark)
		}},
		{"and the driver restarted before it answered", func(w *world) {
			w.indi.presetState(dome, domePark, "Alert")
			w.api.recreate("lab-dome")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "PARK")
				w.indi.hold(dome, domePark)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
				w.weather("Alert")
				time.Sleep(time.Minute)
				sent := w.indi.count(site, dome+"."+domePark)
				w.indi.release(dome, domePark)
				c.stops(w)
				time.Sleep(time.Hour)
				w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
				if n := w.indi.count(site, dome+"."+domePark) - sent; n != 0 {
					t.Errorf("the dome got %d changes after a person stopped it, want none", n)
				}
			})
		})
	}
}

// The driver ended before it answered, but the mount had begun to move:
// its driver comes back and says that it is neither parked nor unparked.
// Somebody can have stopped it, so only a person moves it again.
func TestAMountThatComesBackHalfwayIsAStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		comes func(*indiWorld)
	}{
		{"with a fault", func(w *indiWorld) { w.presetState(scope, mountPark, "Alert") }},
		{"with no member On", func(w *indiWorld) { w.preset(scope, mountPark, "") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.hold(scope, mountPark)
				w.weather("Alert")
				time.Sleep(time.Minute)
				w.indi.release(scope, mountPark)
				sent := w.indi.count("east-telescope", scope+"."+mountPark)
				c.comes(w.indi)
				w.api.deleteNamed(podsCollection, "east-mount")
				time.Sleep(time.Hour)
				w.wantMoveStopped(observatory.MountKind, "east", "True StoppedShort")
				if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
					t.Errorf("the mount got %d changes after it came back, want none", n)
				}
			})
		})
	}
}

// A mount stopped on its way to its park in the rain, so the dome stays
// open. Once the mount has parked, the dome closes by itself.
func TestTheDomeFollowsAMountThatParksAfterARetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.weather("Alert")
		w.until(time.Minute, "the mount does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.stopHalfway("east-telescope", scope, mountPark)
		w.wantMoveStopped(observatory.MountKind, "east", "True StoppedShort")
		time.Sleep(time.Hour)
		if got := w.indi.parked(site, dome, domePark); !strings.Contains(got, "UNPARK") {
			t.Fatalf("DOME_PARK = %q over a mount that stopped, want it open", got)
		}
		w.indi.still(scope, mountPark)
		w.annotateRetry(observatory.MountKind, "east")
		w.domeIs(time.Minute, "Ok PARK")
	})
}
