package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
	"github.com/liken-sh/liken/observatory-operator/phd2/phd2test"
)

// disconnect closes every connection to the guiders' PHD2s, which go on
// running, and refuses each new one for some time.
func (w *guiderWorld) disconnect(refuse time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.refuseUntil = time.Now().Add(refuse)
	for _, c := range w.conns {
		c.Close()
	}
	w.conns = nil
}

// guidingWorld returns a Ready reservation whose PHD2 guides.
func guidingWorld(t *testing.T) (*world, *phd2test.Server) {
	w := readyGuider(t)
	phd2 := w.guiders.phd2("east-guider")
	phd2.Set(func(s *phd2test.Server) { s.AppState = "Guiding" })
	phd2.Broadcast(phd2test.Event("StartGuiding", nil))
	w.until(time.Minute, "the Guider is not Guiding", func() bool { return guider(w).Status.State == observatory.GuiderGuiding })
	return w, phd2
}

// stoppedAtPark records whether PHD2 had got stop_capture when the
// operator parked the mount.
func (w *world) stoppedAtPark(phd2 *phd2test.Server) *string {
	at := "the mount was not parked"
	w.indi.mu.Lock()
	defer w.indi.mu.Unlock()
	w.indi.onSent = func(change string) {
		if strings.Contains(change, scope+"."+mountPark) {
			at = phd2.Received()
		}
	}
	return &at
}

// The operator can have no connection to PHD2 when a session ends. PHD2
// still guides then, and a guide pulse would reach a mount that parks.
func TestStopWorkWaitsForTheConnectionToPHD2(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		end  func(w *world, end func())
	}{
		{"after the operator restarted", func(w *world, end func()) {
			w.halt()
			end()
			w.guiders.disconnect(3 * time.Second)
			w.start()
		}},
		{"after the connection closed", func(w *world, end func()) {
			w.guiders.disconnect(3 * time.Second)
			end()
		}},
		{"after the connection closed for a moment", func(w *world, end func()) {
			w.guiders.disconnect(0)
			end()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w, phd2 := guidingWorld(t)
				phd2.Clear()
				atPark := w.stoppedAtPark(phd2)
				c.end(w, func() { w.api.deleteNamed(kindCollection(observatory.ReservationKind), "east-tonight") })
				w.until(10*time.Minute, "the Reservation is still there", func() bool {
					_, ok := w.reservation("east-tonight")
					return !ok
				})
				if !strings.Contains(*atPark, "stop_capture") {
					t.Errorf("when the mount parked, PHD2 had received %q, want stop_capture", *atPark)
				}
			})
		})
	}
}

// A PHD2 that never answers can still guide, so StopWork fails. The mount
// parks all the same, after at most abortLimit.
func TestAPHD2ThatNeverAnswersDelaysTheParkForOneLimit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lose func(w *world)
	}{
		{"PHD2 refuses each connection", func(w *world) { w.guiders.disconnect(24 * time.Hour) }},
		{"the pod's node stopped reporting", func(w *world) { w.api.setPodUnready("east-guider") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w, _ := guidingWorld(t)
				c.lose(w)
				w.endIn("east-tonight", "east", time.Minute)
				r := w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
				stop, parks := stepOf(r, observatory.StepStopWork), stepOf(r, observatory.StepDeactivation)
				const want = "PHD2 in pod east-guider did not answer, so it can still be guiding: delete the pod and retry"
				if stop.State != observatory.StepFailed || !strings.Contains(stop.Summary, want) {
					t.Errorf("StopWork is %s: %s\nwant Failed with %q", stop.State, stop.Summary, want)
				}
				if waited := parks.StartTime.Sub(*stop.StartTime); parks.State != observatory.StepDone || waited > abortLimit+time.Second {
					t.Errorf("Deactivation is %s and began %v after StopWork, want Done and at most %v", parks.State, waited, abortLimit)
				}

				w.api.deleteNamed(podsCollection, "east-guider")
				w.settle()
				w.retry("east-tonight")
				w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
			})
		})
	}
}

// A guider's pod that has no running PHD2 can't be guiding, so StopWork has
// nothing to wait for.
func TestStopWorkDoesNotWaitForAGuiderThatDoesNotRun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w, _ := guidingWorld(t)
		w.api.holdPending("east-guider")
		w.api.deleteNamed(podsCollection, "east-guider")
		w.until(time.Minute, "the guider's pod is not back", func() bool { return slices.Contains(w.api.names(podsCollection), "east-guider") })
		w.endIn("east-tonight", "east", time.Minute)
		r := w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
		if s := stepOf(r, observatory.StepStopWork); s.StopTime.Sub(*s.StartTime) > time.Second {
			t.Errorf("StopWork took %v, want no wait", s.StopTime.Sub(*s.StartTime))
		}
	})
}
