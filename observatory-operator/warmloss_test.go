package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const sensor = "CCD_TEMPERATURE"

// warmingWorld ends a reservation and returns while its camera warms.
// The sensor has got to -4 °C, and the driver is Busy. The driver
// completes the next change at once.
func warmingWorld(t *testing.T) *world {
	w := readyWorld(t)
	w.indi.move(camera, sensor)
	w.endIn("east-tonight", "east", time.Minute)
	w.until(20*time.Minute, "the camera does not warm", func() bool { return w.warms() == 1 })
	w.indi.report(camera, sensor, "CCD_TEMPERATURE_VALUE", "-4")
	w.indi.still(camera, sensor)
	w.settle()
	return w
}

// warms returns how many times the operator asked the camera to warm.
func (w *world) warms() int {
	n := 0
	for _, change := range w.indi.changes() {
		if change == warmCamera {
			n++
		}
	}
	return n
}

// The driver of a camera, its server, or the network to them can go away
// while the camera warms. When the camera is back, the warm goes on.
func TestAWarmGoesOnWhenTheCameraReturns(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lose func(w *world)
	}{
		{"after its driver restarted", func(w *world) { w.api.recreate("east-main-camera") }},
		{"after its server restarted", func(w *world) { w.api.recreate("east-telescope") }},
		{"after the connection dropped", func(w *world) { w.indi.cut("east-telescope") }},
		{"after its driver restarted when it had accepted the setpoint", func(w *world) {
			w.indi.setState("east-telescope", camera, sensor, "Ok")
			w.settle()
			w.api.recreate("east-main-camera")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := warmingWorld(t)
				c.lose(w)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				w.ranItsDeactivation(observatory.CameraKind, "east-main")
				if n := w.warms(); n != 2 {
					t.Errorf("the camera was asked to warm %d times, want once before the loss and once after it", n)
				}
			})
		})
	}
}

// A camera that stays away, or that returns and can't read its sensor,
// may be cold, so the warm fails at its timeout.
func TestAWarmFailsWhenTheCameraReportsNoTemperature(t *testing.T) {
	t.Parallel()
	const advice = ": repair it and retry, or remove spec.deactivation from Camera east-main and retry"
	cases := []struct {
		name, want string
		lose       func(w *world)
	}{
		{"it does not connect", "no temperature from Camera east-main: waiting for Camera east-main to be connected and set up", func(w *world) {
			w.indi.hold(camera, "CONNECTION")
		}},
		{"it returns with no sensor", "no temperature from Camera east-main: waiting for its driver to report one" + advice, func(w *world) {
			w.indi.withhold(camera, sensor)
		}},
		{"it returns and can't read its sensor", "no temperature from Camera east-main: waiting for its driver to report one" + advice, func(w *world) {
			w.indi.presetText(camera, sensor, "CCD_TEMPERATURE_VALUE", "nan")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := warmingWorld(t)
				c.lose(w)
				w.api.recreate("east-main-camera")
				r := w.phase("east-tonight", observatory.ReservationFailed, 20*time.Minute)
				text := stepText(stepOf(r, observatory.StepDeactivation))
				if !strings.Contains(text, "timed out after 10 min") || !strings.Contains(text, c.want) || !strings.Contains(text, advice) || strings.Contains(text, "NaN") {
					t.Errorf("Deactivation =\n%s\nwant the timeout, %q, and %q", text, c.want, advice)
				}
				if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
					t.Errorf("SafeToPowerOff = %s, want False", got)
				}
			})
		})
	}
}

// A camera that goes away while the activation cools it is cooled when it
// is back, and the reservation becomes Ready.
func TestACoolGoesOnWhenTheCameraReturns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.move(camera, sensor)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		cools := func() int { return w.indi.count("east-telescope", camera+"."+sensor) }
		w.until(10*time.Minute, "the camera does not cool", func() bool { return cools() == 1 })
		w.indi.still(camera, sensor)
		w.api.recreate("east-main-camera")
		w.phase("east-tonight", observatory.ReservationReady, 5*time.Minute)
	})
}
