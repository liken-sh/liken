package main

// The end of a Ready reservation comes on time, whatever its runner is
// doing: spec.end or a delete ends the runner's steady work, and a pod
// that does not stop holds nothing up (steady.go).

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// endIn sets a reservation's spec.end to a time from now.
func (w *world) endIn(name, telescope string, after time.Duration) {
	w.reserve(name, map[string]any{"telescope": telescope, "holder": "desktop",
		"end": time.Now().Add(after).UTC().Format(time.RFC3339)})
}

// ranItsDeactivation checks that a resource's last deactivation ended
// Done. After a release the driver is gone, so the run is what is left
// of a park.
func (w *world) ranItsDeactivation(kind observatory.Kind, name string) {
	w.t.Helper()
	if run := lastRun(w.t, w, kind, name, observatory.TriggerDeactivation); run.State != observatory.StepDone {
		w.t.Errorf("the deactivation of %s %s is %q with the summary %q, want Done", kind.Name, name, run.State, run.Summary)
	}
}

// The focuser's node is gone, so its pod stays terminating.
func TestAPodThatNeverStopsDoesNotHoldTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.holdPod("east-focuser")
		w.api.deleteNamed(podsCollection, "east-focuser")
		time.Sleep(time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.wantParked(site, dome, domePark)
		w.ranItsDeactivation(observatory.MountKind, "east")
		r, _ := w.reservation("east-tonight")
		want := "Timed out after 2 min: stopping pods east-focuser"
		if got := stepText(stepOf(r, observatory.StepStopDevices)); got != want {
			t.Errorf("the StopDevices step is %q, want %q", got, want)
		}
	})
}

// A runner that waited for the weather station's pod under the site's
// lock would keep every telescope of the observatory from closing up.
func TestASitePodThatNeverStopsDoesNotHoldEveryTelescope(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.holdPod("lab-weatherstation")
		w.api.deleteNamed(podsCollection, "lab-weatherstation")
		time.Sleep(time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.endIn("west-tonight", "west", time.Minute)
		time.Sleep(time.Hour)
		synctest.Wait()
		w.ranItsDeactivation(observatory.MountKind, "east")
		w.ranItsDeactivation(observatory.MountKind, "west")
		w.ranItsDeactivation(observatory.DomeKind, "lab")
	})
}

// A deleted device's pod that does not stop is the same: the runner
// looks again when the pod changes, and finishes the delete then.
func TestADeletedDevicesPodThatNeverStopsDoesNotHoldTheSite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.holdPod("lab-weatherstation")
		w.api.deleteNamed(kindCollection(observatory.WeatherStationKind), "lab")
		w.until(time.Minute, "the station's pod is not deleted", func() bool {
			p, _ := w.api.object(podsCollection, "lab-weatherstation")
			return p["metadata"].(map[string]any)["deletionTimestamp"] != nil
		})
		// The runner that holds the site's lock delays the other one.
		lock := w.operator().siteLock("lab")
		w.until(time.Second, "the site's lock is held", func() bool { return len(lock) == 0 })

		w.releasePod("lab-weatherstation")
		w.gone(observatory.WeatherStationKind, "lab", time.Minute)
		want := "PodDeleted: Deleted pod lab-weatherstation because the WeatherStation was deleted while Reservation "
		got := eventsAbout(w.api, observatory.WeatherStationKind, "lab", reasonPodDeleted)
		if len(got) != 1 || len(got[0]) < len(want) || got[0][:len(want)] != want {
			t.Errorf("the PodDeleted Events are %q, want one that starts with %q", got, want)
		}
	})
}

// The dust cap closes when spec.end passes. The runner stops waiting for
// it, and the Deactivation step waits for the same move without sending
// it again.
func TestTheEndFindsADeletedDevicesDeactivationUnderWay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move("Dust Cover Simulator", "CAP_PARK")
		before := w.indi.count("east-telescope", "Dust Cover Simulator.CAP_PARK")
		w.api.deleteNamed(kindCollection(observatory.DustCapKind), "east")
		w.until(time.Minute, "the dust cap does not start to close", func() bool {
			return w.indi.parked("east-telescope", "Dust Cover Simulator", "CAP_PARK") == "Busy PARK"
		})
		w.endIn("east-tonight", "east", 10*time.Second)
		w.until(time.Minute, "the Deactivation step does not start", func() bool {
			r, _ := w.reservation("east-tonight")
			return stepOf(r, observatory.StepDeactivation).State == observatory.StepRunning
		})
		w.settle()
		w.indi.setState("east-telescope", "Dust Cover Simulator", "CAP_PARK", "Ok")
		w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
		w.gone(observatory.DustCapKind, "east", time.Minute)
		if n := w.indi.count("east-telescope", "Dust Cover Simulator.CAP_PARK") - before; n != 1 {
			t.Errorf("the dust cap was asked to close %d times, want once", n)
		}
	})
}

// East's runner parks a deleted dome when east's reservation ends. West
// still uses the observatory, so west's runner takes the park over
// before it stops the dome's driver.
func TestAnotherRunnerFinishesTheParkOfADeletedDome(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"east", "west"} {
		t.Run(first+" ends", func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				for _, server := range []string{"east-telescope", "west-telescope"} {
					w.indi.ask(server, scope, mountPark, "PARK=On", "UNPARK=Off")
				}
				w.relayedLast(site, mountPark, mountsParkedToLab)
				w.indi.move(dome, domePark)
				before := w.indi.count(site, dome+"."+domePark)
				w.api.deleteNamed(kindCollection(observatory.DomeKind), "lab")
				w.until(time.Minute, "the dome does not start to park", func() bool {
					return w.indi.parked(site, dome, domePark) == "Busy PARK"
				})
				w.endIn(first+"-tonight", first, 10*time.Second)
				time.Sleep(time.Minute)
				synctest.Wait()
				if _, exists := w.api.object(podsCollection, "lab-dome"); !exists {
					t.Error("the dome's pod is gone while the dome still moves")
				}
				w.indi.setState(site, dome, domePark, "Ok")
				w.gone(observatory.DomeKind, "lab", 10*time.Minute)
				if n := w.indi.count(site, dome+"."+domePark) - before; n != 1 {
					t.Errorf("the dome was asked to park %d times, want once", n)
				}
			})
		})
	}
}

// A camera refuses to connect, so the session fails before its Activation
// step. The simulated mount and dome start unparked, as real ones do when
// somebody left them so. The end of the reservation still parks them.
func TestASessionThatFailsBeforeItsActivationParksAtTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.refuse(camera, "CONNECTION")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		w.ranItsDeactivation(observatory.MountKind, "east")
		w.ranItsDeactivation(observatory.DomeKind, "lab")
	})
}
