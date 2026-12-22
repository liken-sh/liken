package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// safeToPowerOff returns the status of a reservation's SafeToPowerOff.
func (w *world) safeToPowerOff(name string) observatory.ConditionStatus {
	w.t.Helper()
	r, _ := w.reservation(name)
	return conditionOf(r.Status.Conditions, observatory.ConditionSafeToPowerOff).Status
}

// A device that the session connected and that is silent at the end is
// not safe to power off. Its action fails, and says what it waited for.
func TestASilentDeviceFailsTheDeactivation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, device, pod, want string
	}{
		{"a mount", scope, "east-mount", "Mount east state: Parked Failed: "},
		{"a cooled camera", camera, "east-main-camera", "Camera east-main warm: 5 °C within 0.5 °C Failed: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.hold(c.device, "CONNECTION")
				w.api.deleteNamed(podsCollection, c.pod)
				time.Sleep(time.Minute)
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(time.Hour)
				synctest.Wait()
				if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
					t.Errorf("SafeToPowerOff = %s, want False", got)
				}
				r, _ := w.reservation("east-tonight")
				if text := stepText(stepOf(r, observatory.StepDeactivation)); !strings.Contains(text, c.want) || !strings.Contains(text, "to be connected and set up") {
					t.Errorf("Deactivation =\n%s\nwant %q and the wait for the connection", text, c.want)
				}
			})
		})
	}
}

// The park waits for the mount's connection within its own timeout.
func TestAMountThatReturnsDuringTheDeactivationParks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(scope, "CONNECTION")
		w.api.deleteNamed(podsCollection, "east-mount")
		w.endIn("east-tonight", "east", time.Minute)
		time.Sleep(5 * time.Minute)
		w.indi.release(scope, "CONNECTION")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		w.ranItsDeactivation(observatory.MountKind, "east")
		w.ranItsDeactivation(observatory.DomeKind, "lab")
	})
}

// A mount's pod disappears after the end, when no runner keeps the pods
// any more. The deactivation starts it again to park the mount.
func TestAMountWhosePodDisappearsAtTheEndParks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move("Dust Cover Simulator", "CAP_PARK")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(5*time.Minute, "the dust cap does not close", func() bool {
			return lastRun(t, w, observatory.DustCapKind, "east", observatory.TriggerDeactivation).State == observatory.StepRunning
		})
		w.api.deleteNamed(podsCollection, "east-mount")
		time.Sleep(time.Minute)
		w.indi.setState("east-telescope", "Dust Cover Simulator", "CAP_PARK", "Ok")
		time.Sleep(time.Hour)
		synctest.Wait()
		w.ranItsDeactivation(observatory.MountKind, "east")
	})
}

// The operator and the mount's driver both restart while the mount
// parks. The new driver can't say whether the move had started, so the
// operator does not send the park again: a person may have stopped it.
func TestAParkThatMayHaveStartedIsNotSentAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the mount does not park", func() bool { return w.indi.count("east-telescope", scope+"."+mountPark) > 0 })
		w.settle()
		parks := w.indi.count("east-telescope", scope+"."+mountPark)
		w.halt()
		w.api.recreate("east-mount")
		w.start()
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count("east-telescope", scope+"."+mountPark); n != parks {
			t.Errorf("the park was sent %d times after the restart, want none", n-parks)
		}
		if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
			t.Errorf("SafeToPowerOff = %s, want False", got)
		}
	})
}

// A guide camera with no cooler is as warm as it can be.
func TestAWarmWithNoCoolerIsDone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.CameraKind, "east-main", func(spec map[string]any) { delete(spec, "activation") })
		w.indi.withhold(camera, "CCD_TEMPERATURE")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 15*time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		r := w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		want := "Camera east-main warm: 5 °C within 0.5 °C Done: No cooler on Camera east-main: no CCD_TEMPERATURE"
		if text := stepText(stepOf(r, observatory.StepDeactivation)); !strings.Contains(text, want) {
			t.Errorf("Deactivation =\n%s\nwant %q", text, want)
		}
	})
}
