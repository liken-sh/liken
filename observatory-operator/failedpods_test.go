package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// failsWithTheDomeOpen reserves the east telescope, whose mount unparks
// and whose next action fails.
func failsWithTheDomeOpen(t *testing.T) *world {
	w := startWorld(t)
	w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
	w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
	w.amend(observatory.MountKind, "east", func(spec map[string]any) {
		spec["activation"] = append(spec["activation"].([]any), map[string]any{"job": map[string]any{"image": "example/fails"}})
	})
	w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
	w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
	if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
		t.Fatalf("DOME_PARK = %q after the activation failed, want the dome open", got)
	}
	return w
}

// A Failed reservation leaves the roof open, and then a pod that the
// closing needs goes away. The operator creates it again, and the rain
// closes the roof.
func TestTheRoofOfAFailedReservationClosesAfterItLostAPod(t *testing.T) {
	t.Parallel()
	for _, pod := range []string{"lab-dome", "lab-weatherstation", "lab-observatory", "east-mount", "east-telescope"} {
		t.Run(pod, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := failsWithTheDomeOpen(t)
				w.api.deleteNamed(podsCollection, pod)
				time.Sleep(time.Minute)
				w.weather("Alert")
				w.until(5*time.Minute, "the mount does not park and the dome does not close", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
				})
			})
		})
	}
}

// The new pod of the dome is not Ready yet when a person retries the
// reservation. The retry goes on with that pod.
func TestARetryGoesOnWithThePodOfAFailedReservation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := failsWithTheDomeOpen(t)
		w.api.holdPending("lab-dome")
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(time.Minute)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "activation") })
		w.retry("east-tonight")
		w.settle()
		w.api.setPodReady("lab-dome")
		w.phase("east-tonight", observatory.ReservationReady, 15*time.Minute)
		w.weather("Alert")
		w.domeIs(5*time.Minute, "Ok PARK")
	})
}

// The new pod of the dome is not Ready yet when a person deletes the
// reservation. The deactivation closes the dome with that pod, and no pod
// stays.
func TestADeleteWaitsForThePodOfAFailedReservation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := failsWithTheDomeOpen(t)
		w.api.holdPending("lab-dome")
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(time.Minute)
		w.api.deleteNamed(kindCollection(observatory.ReservationKind), "east-tonight")
		time.Sleep(time.Minute)
		w.api.setPodReady("lab-dome")
		w.until(30*time.Minute, "the reservation does not go away", func() bool {
			_, exists := w.reservation("east-tonight")
			return !exists
		})
		if got := w.lastDomePark(); !strings.Contains(got, " PARK=On") {
			t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
		}
		time.Sleep(time.Hour)
		if pods := w.api.names(podsCollection); len(pods) > 0 {
			t.Errorf("the pods %q are left, want none", pods)
		}
	})
}

// stopSiteFailsOnTheServer ends a session whose StopSite step waits in
// vain for the end of the server's pod. No device draws power from a
// Switch.
func stopSiteFailsOnTheServer(t *testing.T) *world {
	w := startWorld(t)
	w.readyTogether("west-tonight")
	w.holdPod("lab-observatory")
	w.endIn("west-tonight", "west", time.Minute)
	w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
	w.wantFailed("west-tonight", observatory.StepStopSite, "lab-observatory")
	return w
}

// A step that stops the equipment can fail after it stopped a pod. No new
// pod takes the place of one that the step stopped, and the dome whose
// output is off gets none either.
func TestAFailedStopStartsNoPodAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// fails returns a world whose reservation failed in the step.
		fails func(*testing.T) *world
		// gone goes away after that, and must not come back.
		gone string
	}{
		{"StopDevices", func(t *testing.T) *world {
			w := readyWorld(t)
			w.holdPod("east-mount")
			w.endIn("east-tonight", "east", time.Minute)
			w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
			return w
		}, "east-focuser"},
		{"StopSite, after it switched the dome off", func(t *testing.T) *world { return stopSiteFailsAfterThePower(t, func(*world) {}) }, "lab-dome"},
		{"StopSite, whose server does not stop, with no output to switch off", stopSiteFailsOnTheServer, "lab-dome"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := c.fails(t)
				w.api.deleteNamed(podsCollection, c.gone)
				time.Sleep(time.Hour)
				synctest.Wait()
				if pods := w.api.names(podsCollection); slices.Contains(pods, c.gone) {
					t.Errorf("the pods are %q, want no new %s", pods, c.gone)
				}
			})
		})
	}
}

// StopSite failed after it had begun to stop the observatory, and its retry
// found the dome open and could not close it. The dome is in use again, so
// it gets a new pod, and closes when it rains.
func TestADomeThatStopSiteFoundOpenClosesInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := stopSiteFailsOnTheServer(t)
		w.releasePod("lab-observatory")
		w.indi.preset(dome, domePark, "UNPARK")
		w.indi.refuse(dome, domePark)
		w.retry("west-tonight")
		time.Sleep(30 * time.Minute)
		w.wantFailed("west-tonight", observatory.StepStopSite, "Dome lab")
		w.indi.accept(dome, domePark)
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(time.Minute)
		w.weather("Alert")
		w.domeIs(5*time.Minute, "Ok PARK")
	})
}
