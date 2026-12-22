package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const dustCap = "Dust Cover Simulator"

// wantFailed checks that a step failed and that its summary has each of
// the texts.
func (w *world) wantFailed(name string, step observatory.StepName, texts ...string) {
	w.t.Helper()
	r, _ := w.reservation(name)
	s := stepOf(r, step)
	if s.State != observatory.StepFailed || r.Status.Phase != observatory.ReservationFailed {
		w.t.Errorf("%s of %s is %s and the reservation is %s, want both Failed", step, name, s.State, r.Status.Phase)
	}
	for _, text := range texts {
		if !strings.Contains(s.Summary, text) {
			w.t.Errorf("%s = %q, want %q in it", step, s.Summary, text)
		}
	}
}

// A run writes its last action and then ends, and both can happen while
// follow copies the actions. The step's record still gets the last action,
// and doesn't say of a camera in a Released reservation that it warms.
func TestTheStepHasTheEndOfItsLastAction(t *testing.T) {
	t.Parallel()
	o := &operator{changed: newChangeNotifier(nil)}
	o.runs = newRunRecords(o.changed)
	cam := resource{kind: observatory.CameraKind, meta: observatory.ObjectMeta{Name: "east-main"},
		procedures: observatory.Procedures[action]{Deactivation: []action{{}}}}
	since := time.Now()
	record := func(state observatory.StepState) {
		o.runs.put(cam.record(), observatory.ProcedureRun{Trigger: observatory.TriggerDeactivation, Since: &since, State: state,
			Actions: []observatory.ActionRun{{Action: "warm: 5 °C", State: state}}})
	}
	record(observatory.StepRunning)
	r := &runner{o: o, status: observatory.ReservationStatus{Steps: []observatory.Step{{Name: observatory.StepDeactivation}}}}
	members := []stepRun{{res: cam, since: since}}
	runs := &closingRuns{r: r, w: &stepWork{r: r, name: observatory.StepDeactivation, report: func(string) {}},
		plan: &stepPlan{trigger: observatory.TriggerDeactivation, tiers: [][]stepRun{members}}}
	runs.follow(members, func(stepRun) bool {
		record(observatory.StepDone)
		return true
	})
	if got := r.step(observatory.StepDeactivation).Actions; len(got) != 1 || got[0].State != observatory.StepDone {
		t.Errorf("the step's actions are %+v, want one that is Done", got)
	}
}

func TestADustCapThatSticksKeepsNothingElseOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(dustCap, "CAP_PARK")
		w.endIn("east-tonight", "east", time.Minute)
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
		w.wantFailed("east-tonight", observatory.StepDeactivation, "DustCap east: state: Closed")
	})
}

// Each failure is in the summary. The mount refuses its park, so the
// lock refuses the dome's.
func TestTheDeactivationNamesEveryFailure(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(dustCap, "CAP_PARK")
		w.indi.refuse(scope, mountPark)
		w.endIn("east-tonight", "east", time.Minute)
		time.Sleep(time.Hour)
		synctest.Wait()
		w.wantFailed("east-tonight", observatory.StepDeactivation, "DustCap east: state: Closed", "Mount east: state: Parked", "Dome lab: state: Parked: Dome lab refused to park")
		if got := w.indi.parked(site, dome, domePark); got == "Ok PARK" {
			t.Errorf("DOME_PARK = %q over a mount that is not parked", got)
		}
	})
}

// After a failure, the devices keep their connection for the person who
// looks at them.
func TestAFailedStopStillParksAndThenWaitsForAPerson(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(camera, "CCD_EXPOSURE")
		w.indi.ask("east-telescope", camera, "CCD_EXPOSURE", "CCD_EXPOSURE_VALUE=300")
		w.indi.hold(camera, "CCD_ABORT_EXPOSURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
		w.wantFailed("east-tonight", observatory.StepStopWork, "Camera east-main")
		w.wantConnected("east-telescope", camera, time.Second)

		w.indi.release(camera, "CCD_ABORT_EXPOSURE")
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// An operator that stops after StopWork failed still parks when it
// returns.
func TestANewOperatorParksAfterAFailedStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(camera, "CCD_EXPOSURE")
		w.indi.ask("east-telescope", camera, "CCD_EXPOSURE", "CCD_EXPOSURE_VALUE=300")
		w.indi.hold(camera, "CCD_ABORT_EXPOSURE")
		w.indi.move(dustCap, "CAP_PARK")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "StopWork does not fail", func() bool {
			r, _ := w.reservation("east-tonight")
			s := findStep(r.Status.Steps, observatory.StepDeactivation)
			return s != nil && s.State == observatory.StepRunning
		})
		w.restart()
		w.indi.setState("east-telescope", dustCap, "CAP_PARK", "Ok")
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
	})
}

// A camera that does not answer its abort does not use up the time of
// the mount, whose slew stops at once.
func TestTheMountStopsWhileACameraDoesNotAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(camera, "CCD_EXPOSURE")
		w.indi.ask("east-telescope", camera, "CCD_EXPOSURE", "CCD_EXPOSURE_VALUE=300")
		w.indi.hold(camera, "CCD_ABORT_EXPOSURE")
		w.indi.setState("east-telescope", scope, "EQUATORIAL_EOD_COORD", "Busy")
		end := time.Now().Add(time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(5*time.Minute, "the mount is not asked to stop", func() bool {
			return w.indi.count("east-telescope", scope+".TELESCOPE_ABORT_MOTION") > 0
		})
		if took := time.Since(end); took > 5*time.Second {
			t.Errorf("the mount was asked to stop %s after the end, want at once", took)
		}
	})
}

// The warm-up takes minutes. The mount and the dome park beside it, and
// the devices stay connected until it ends.
func TestTheRoofDoesNotWaitForAWarmUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CCD_TEMPERATURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(3*time.Minute, "the dome does not park beside the warm-up", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.settle()
		if run := lastRun(t, w, observatory.CameraKind, "east-main", observatory.TriggerDeactivation); run.State != observatory.StepRunning {
			t.Errorf("the camera's deactivation is %s, want Running", run.State)
		}
		w.wantConnected("east-telescope", camera, time.Second)
	})
}

// One telescope's cap failed hours ago. Its mount parked, so the
// observatory's other telescope can end its night and close the roof,
// also when the operator restarted in between.
func TestAFailedReservationLetsGoOfTheRoof(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*world){
		"with the same operator": func(*world) {},
		"with a new operator":    func(w *world) { w.restart() },
	}
	for name, between := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				w.indi.refuse(dustCap, "CAP_PARK")
				w.endIn("east-tonight", "east", time.Minute)
				w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
				between(w)
				w.endIn("west-tonight", "west", time.Minute)
				w.wantParked(site, dome, domePark)
			})
		})
	}
}

// The mount refused its park, and the camera still warms when the
// operator restarts. The new operator goes on with the step and does not
// send the park again.
func TestANewOperatorDoesNotRepeatAFailedPark(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(scope, mountPark)
		w.indi.hold(camera, "CCD_TEMPERATURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the mount's park does not fail", func() bool {
			return lastRun(t, w, observatory.MountKind, "east", observatory.TriggerDeactivation).State == observatory.StepFailed
		})
		w.settle()
		parks := w.indi.count("east-telescope", scope+"."+mountPark)
		w.restart()
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count("east-telescope", scope+"."+mountPark); n != parks {
			t.Errorf("the park was sent %d times after the restart, want none", n-parks)
		}
		w.wantFailed("east-tonight", observatory.StepDeactivation, "Mount east")

		w.indi.accept(scope, mountPark)
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// The operator restarts while the dome waits for a job of its own
// deactivation, after the observatory stopped being Active.
func TestANewOperatorGoesOnWithTheDomesPark(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(dome, domePark)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.settle()
		w.restart()
		time.Sleep(time.Minute)
		w.indi.setState(site, dome, domePark, "Ok")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		w.ranItsDeactivation(observatory.DomeKind, "lab")
	})
}

// The second night's activation fails at the dome, before the telescope
// becomes Active. The mount's park must not count as done because the
// night before ended with one.
func TestANightThatFailedEarlyParksItsMount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		first := lastRun(t, w, observatory.MountKind, "east", observatory.TriggerDeactivation)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.refuse(dome, domePark)
		w.endIn("east-later", "east", time.Hour)
		w.phase("east-later", observatory.ReservationFailed, 30*time.Minute)
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if run := lastRun(t, w, observatory.MountKind, "east", observatory.TriggerDeactivation); run.Since.Equal(*first.Since) {
			t.Errorf("the mount's last deactivation is still the first night's, from %s", first.Since)
		}
	})
}
