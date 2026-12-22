package main

// The end of a session that cannot do one of the actions that leave the
// equipment safe.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// A driver that restarts and no longer defines its device's interface
// leaves the operator with nothing to park, close, or warm the device
// with. The session used the device, so the telescope is not safe to
// power off, and a dome keeps its power.
func TestADeviceThatNoLongerServesIsNotSafeToPowerOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind              observatory.Kind
		name, device, pod string
		answers           bool
		want              string
	}{
		{observatory.MountKind, "a mount", scope, "east-mount", true, "Mount east: state: Parked: not done"},
		{observatory.DomeKind, "a dome", dome, "lab-dome", true, "Dome lab: state: Parked"},
		{observatory.CameraKind, "a camera", camera, "east-main-camera", true, "Camera east-main: warm"},
		{observatory.CameraKind, "a camera that answers nothing", camera, "east-main-camera", false, "Camera east-main: warm"},
		{observatory.DomeKind, "a dome that answers nothing", dome, "lab-dome", false, "Dome lab: state: Parked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := poweredDome(t)
				for _, p := range observatory.Standards[c.kind].Detect {
					w.indi.withhold(c.device, p)
				}
				w.indi.answers(c.device, c.answers)
				w.api.deleteNamed(podsCollection, c.pod)
				time.Sleep(5 * time.Minute)
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(2 * time.Hour)
				synctest.Wait()
				w.wantFailed("east-tonight", observatory.StepDeactivation, c.want)
				if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
					t.Errorf("SafeToPowerOff = %q, want False", got)
				}
				if w.indi.sentBefore(labOutput("1", "ON"), labOutput("1", "OFF")) {
					t.Error("the dome lost its power")
				}
			})
		})
	}
}

// The device never works again. The message says how a person ends the
// session, and that way works.
func TestTheWayOutOfASessionWithADeadDevice(t *testing.T) {
	t.Parallel()
	removeFinalizer := func(w *world, kind observatory.Kind, name string) {
		w.api.deleteNamed(kindCollection(kind), name)
		time.Sleep(time.Minute)
		w.dropFinalizer(kind, name)
		w.api.deleteNamed(kindCollection(kind), name)
		w.gone(kind, name, time.Minute)
		time.Sleep(time.Minute)
	}
	removeDeactivation := func(w *world, kind observatory.Kind, name string) {
		w.amend(kind, name, func(spec map[string]any) { delete(spec, "deactivation") })
	}
	for _, c := range []struct {
		kind              observatory.Kind
		name, device, pod string
		want              string
		wayOut            func(*world, observatory.Kind, string)
	}{
		{observatory.CameraKind, "east-main", camera, "east-main-camera",
			"repair it and retry, or remove spec.deactivation from Camera east-main and retry", removeDeactivation},
		{observatory.DomeKind, "lab", dome, "lab-dome",
			"repair it and retry, or close it by hand, remove spec.deactivation from Dome lab, and retry", removeDeactivation},
		{observatory.MountKind, "east", scope, "east-mount",
			"repair it and retry, or park it by hand, delete the Mount, remove the finalizer observatory.liken.sh/deactivate from it, and retry", removeFinalizer},
	} {
		t.Run(c.kind.Name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				for _, p := range observatory.Standards[c.kind].Detect {
					w.indi.withhold(c.device, p)
				}
				w.api.deleteNamed(podsCollection, c.pod)
				time.Sleep(5 * time.Minute)
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(2 * time.Hour)
				w.wantFailed("east-tonight", observatory.StepDeactivation, c.want)
				c.wayOut(w, c.kind, c.name)
				w.retry("east-tonight")
				w.phase("east-tonight", observatory.ReservationReleased, time.Hour)
			})
		})
	}
}

// The dust cap names a device that never had a cover to close. The
// session moved nothing, so the cap's deactivation has nothing to undo.
func TestADeviceThatNeverServedDoesNotKeepTheReservation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.put(observatory.DustCapKind, "east", map[string]any{"opticalTrain": "east-imaging",
			"device": map[string]any{"kind": "FlatPanel", "name": "east"}, "deactivation": []any{map[string]any{"state": "Closed"}}})
		w.endIn("east-tonight", "east", 5*time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// The dome's driver restarts after the Deactivation step parked the
// dome, and comes back without its interface. StopSite can't read
// whether the dome is closed, so it leaves the power on.
func TestStopSiteDoesNotPassOverADomeThatNoLongerServes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.afterDeactivation(func() {
			for _, p := range observatory.Standards[observatory.DomeKind].Detect {
				w.indi.withhold(dome, p)
			}
			w.api.recreate("lab-dome")
		})
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		w.wantFailed("east-tonight", observatory.StepStopSite, "Dome lab")
		if w.indi.sentBefore(labOutput("1", "ON"), labOutput("1", "OFF")) {
			t.Error("the dome lost its power")
		}
	})
}

// answers says whether a driver answers a request for its properties.
func (w *indiWorld) answers(device string, does bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.silent[device] = !does
}

// Somebody removed the finalizer of a reservation whose mount had not
// parked. The mount keeps the dome open, and the Observatory says what
// frees it. Following the message works.
func TestTheObservatorySaysHowToFreeADomeFromAMountThatDidNotPark(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.dropFinalizer(observatory.ReservationKind, "east-tonight")
		w.api.deleteNamed(kindCollection(observatory.ReservationKind), "east-tonight")
		w.until(10*time.Minute, "the mount's pod is still there", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return !exists
		})
		w.settle()
		want := "False Waiting: Waiting for Mount east to report TELESCOPE_PARK " +
			"(its reservation went away before the mount parked: reserve Telescope east again and end the reservation, and the mount parks)"
		if got := w.siteLocks(); got != want {
			t.Errorf("LocksRelayed = %q, want %q", got, want)
		}

		w.endIn("east-again", "east", 5*time.Minute)
		w.phase("east-again", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		if got := w.siteLocks(); !strings.HasPrefix(got, "True Relayed") {
			t.Errorf("LocksRelayed = %q after the mount parked, want it True", got)
		}
	})
}

// siteLocks returns the LocksRelayed condition of the observatory.
func (w *world) siteLocks() string {
	c := w.conditionOn(observatory.ObservatoryKind, "lab", observatory.ConditionLocksRelayed)
	return string(c.Status) + " " + c.Reason + ": " + c.Message
}
