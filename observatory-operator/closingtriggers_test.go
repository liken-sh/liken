package main

// The closing triggers (closingtriggers.go). The example's dome and
// mounts park when the weather station reports unsafe weather, and the
// dome opens again after 20 minutes of safe weather.

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The rain comes while the dome's driver reconnects.
func TestTheRoofClosesWhenItsDriverComesBackInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(dome, "CONNECTION")
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(20 * time.Second)
		w.weather("Alert")
		time.Sleep(10 * time.Second)
		w.indi.release(dome, "CONNECTION")
		w.indi.ask(site, dome, "CONNECTION", "CONNECT=On", "DISCONNECT=Off")
		w.until(time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
	})
}

// Telescope east already parks for the end of its night when the rain
// comes. The dome waits for both mounts, and closes for the rain.
func TestTheRoofClosesInTheRainWhileAnotherTelescopeEnds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.indi.move(scope, mountPark)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "east does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.weather("Alert")
		w.until(time.Minute, "west does not start to park", func() bool {
			return w.indi.parked("west-telescope", scope, mountPark) == "Busy PARK"
		})
		time.Sleep(20 * time.Second)
		w.indi.setState("west-telescope", scope, mountPark, "Ok")
		time.Sleep(20 * time.Second)
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.wantParked(site, dome, domePark)
	})
}

// The rain comes while the activation unparks the mount. The mount
// arrives first, because a second change during a move would stop it,
// and then parks.
func TestTheRoofClosesInTheRainWhileTheMountUnparks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.move(scope, mountPark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(20*time.Minute, "the mount does not start to unpark", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy UNPARK"
		})
		w.weather("Alert")
		time.Sleep(20 * time.Second)
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.until(time.Minute, "the mount does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.until(time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
	})
}

// The rain comes while the activation opens the dome, and that is the
// last action of the dome. The dome arrives, closes, and opens again in
// safe weather, and only then does the mount unpark.
func TestAnActivationOpensTheRoofAgainAfterTheRain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, withheld string }{
		{"a dome with a shutter", ""},
		{"a roll-off roof", "DOME_SHUTTER"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.withhold(dome, c.withheld)
				w.indi.preset(dome, domePark, "PARK")
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.move(dome, domePark)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
				w.weather("Alert")
				time.Sleep(20 * time.Second)
				w.indi.still(dome, domePark)
				w.indi.setState(site, dome, domePark, "Ok")
				w.until(time.Minute, "the dome does not close", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
				time.Sleep(5 * time.Minute)
				if got := w.indi.parked("east-telescope", scope, mountPark); got != "Ok PARK" {
					t.Errorf("TELESCOPE_PARK = %q in the rain, want %q", got, "Ok PARK")
				}

				w.weather("Ok")
				w.phase("east-tonight", observatory.ReservationReady, 5*time.Minute)
				if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
					t.Errorf("DOME_PARK = %q after the activation went on, want %q", got, "Ok UNPARK")
				}
			})
		})
	}
}

// The rain comes when the dome is open and its activation has more to
// do. The activation gives way, and opens the dome again when the weather
// is safe. The trigger that opens the dome after 20 minutes can't do so,
// because it is in force only after the activation.
func TestAnActivationGoesOnAfterTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			spec["activation"] = append(spec["activation"].([]any), map[string]any{"job": map[string]any{"image": "busybox:1.38.0"}, "timeout": "2h"})
		})
		w.api.holdJobs()
		w.indi.preset(dome, domePark, "PARK")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome's job does not start", func() bool { return w.api.creates(jobsPath) == 1 })
		w.settle()
		w.weather("Alert")
		w.until(time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.settle()
		run := lastRun(t, w, observatory.DomeKind, "lab", observatory.TriggerActivation)
		if ended(run.State) || ended(run.Actions[0].State) {
			t.Errorf("the activation in the rain is %+v, want its `state: Unparked` still to do", run)
		}

		w.weather("Ok")
		w.until(time.Minute, "the dome does not open again", func() bool { return w.indi.parked(site, dome, domePark) == "Ok UNPARK" })
		w.api.completeJobs()
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		started := w.eventsWith(observatory.DomeKind, "lab", reasonProcedureStarted)
		if n := len(slices.DeleteFunc(slices.Clone(started), func(e string) bool { return !strings.Contains(e, "activation") || !strings.HasSuffix(e, " x1") })); n != 1 {
			t.Errorf("the Events of the starts are %q, want one for the activation, posted once", started)
		}
	})
}

// completeJobs completes each held Job.
func (a *fakeAPI) completeJobs() {
	a.mu.Lock()
	names := slices.Collect(maps.Keys(a.objects[jobsPath]))
	a.mu.Unlock()
	for _, name := range names {
		a.completeJob(name)
	}
}

// The operator stores that the dome may have moved before it sends the
// change. The rain can come in that time.
func TestTheRoofDoesNotOpenWhenTheRainComesFirst(t *testing.T) {
	t.Parallel()
	for _, after := range []time.Duration{0, 200 * time.Millisecond, 500 * time.Millisecond, 900 * time.Millisecond, 1300 * time.Millisecond, 1700 * time.Millisecond} {
		t.Run(after.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "PARK")
				w.amend(observatory.DomeKind, "lab", func(spec map[string]any) { spec["activation"] = []any{map[string]any{"state": "Unparked"}} })
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(10*time.Minute, "the activation does not start", func() bool {
					r, _ := w.reservation("east-tonight")
					s := findStep(r.Status.Steps, observatory.StepActivation)
					return s != nil && s.State == observatory.StepRunning
				})
				time.Sleep(after)
				w.weather("Alert")
				synctest.Wait()
				sent := w.indi.count(site, dome+"."+domePark)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				if n := w.indi.count(site, dome+"."+domePark); sent == 0 && n != 0 {
					t.Errorf("the dome was asked to move %d times after the rain came, want none, because it was closed", n)
				}
				if got := w.indi.parked(site, dome, domePark); got != "Ok PARK" {
					t.Errorf("DOME_PARK = %q in the rain, want %q", got, "Ok PARK")
				}
			})
		})
	}
}

// The dome opened, and a job of its activation failed after that. The
// reservation is Failed, and the dome still closes for the rain.
func TestTheRoofOfAFailedReservationClosesInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			spec["activation"] = append(spec["activation"].([]any),
				map[string]any{"job": map[string]any{"image": "busybox:1.38.0", "command": []any{"false"}}})
		})
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
		w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
		w.indi.preset(dome, domePark, "PARK")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Fatalf("DOME_PARK = %q after the activation failed, want the dome open", got)
		}
		w.weather("Alert")
		w.wantParked(site, dome, domePark)
	})
}

// The dome opens again after the rain, the rain returns, and the
// operator restarts at that moment. The new operator does not go on with
// the opening.
func TestARestartWhileTheRoofOpensLeavesItClosedInTheRain(t *testing.T) {
	t.Parallel()
	for _, rain := range []time.Duration{0, time.Second, 5 * time.Second, 20 * time.Second} {
		t.Run(rain.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.weather("Alert")
				w.runEnds(observatory.DomeKind, "lab", "triggers[0]", 5*time.Minute)
				w.indi.move(dome, domePark)
				w.weather("Ok")
				w.until(25*time.Minute, "the dome does not start to unpark", func() bool {
					return w.indi.parked(site, dome, domePark) == "Busy UNPARK"
				})
				time.Sleep(5 * time.Second)
				w.weather("Alert")
				time.Sleep(rain)
				w.restart()
				time.Sleep(5 * time.Second)
				// The dome finishes each move that it was asked to make.
				for range 6 {
					w.indi.setState(site, dome, domePark, "Ok")
					time.Sleep(15 * time.Second)
				}
				if got := w.indi.parked(site, dome, domePark); got != "Ok PARK" {
					t.Errorf("DOME_PARK = %q in the rain, want %q", got, "Ok PARK")
				}
				if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop: every move arrived", got)
				}
			})
		})
	}
}

// A dust cap that does not answer holds up the telescope's deactivation.
// The rain must not wait for it.
func TestTheRoofDoesNotWaitForADustCapInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(dustCap, "CONNECTION")
		w.api.deleteNamed(podsCollection, "east-dustcap")
		time.Sleep(time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		time.Sleep(2 * time.Minute)
		w.weather("Alert")
		w.until(30*time.Second, "the dome does not close while the dust cap is silent", func() bool {
			return w.indi.parked(site, dome, domePark) == "Ok PARK"
		})
	})
}

// attempts returns how often the dome's closing trigger was tried.
func (w *world) attempts() int {
	return int(lastRun(w.t, w, observatory.DomeKind, "lab", "triggers[0]").Attempts)
}

// The driver refuses the park. The operator asks again with a wait that
// doubles, and posts one Event for the first failure and one for the
// success.
func TestAClosingTriggerIsTriedUntilTheMoveStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		// A mount that parks in the rain ends a wait early.
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.indi.refuse(dome, domePark)
		w.weather("Alert")
		w.until(time.Minute, "the trigger does not run", func() bool { return w.attempts() == 1 })
		last := time.Now()
		for i, wait := range []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 2 * time.Minute, 2 * time.Minute} {
			w.until(5*time.Minute, "the trigger is not tried again", func() bool { return w.attempts() == i+2 })
			// A try takes a few seconds, and the wait starts at its end.
			if took := time.Since(last); took < wait || took > wait+5*time.Second {
				t.Errorf("try %d started %s after the one before it, want about %s", i+2, took, wait)
			}
			last = time.Now()
		}

		w.indi.accept(dome, domePark)
		w.until(3*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.settle()
		events := untimed(w.eventsWith(observatory.DomeKind, "lab", reasonProcedureStarted, reasonProcedureFailed, reasonProcedureDone))
		var got []string
		for _, e := range events {
			if strings.Contains(e, "Safe=False") && strings.HasSuffix(e, " x1") {
				got = append(got, strings.SplitN(e, ":", 2)[0])
			}
		}
		if want := []string{"Normal ProcedureStarted", "Warning ProcedureFailed", "Normal ProcedureDone"}; !slices.Equal(got, want) {
			t.Errorf("the Events of the closing trigger are %q, want one for each of %q", events, want)
		}
	})
}

// A new operator goes on with the count and the wait of the old one.
func TestANewOperatorGoesOnWithTheTries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(dome, domePark)
		w.weather("Alert")
		w.until(10*time.Minute, "the trigger is not tried 4 times", func() bool { return w.attempts() == 4 })
		w.settle()
		sent := w.indi.count(site, dome+"."+domePark)
		w.restart()
		time.Sleep(50 * time.Second)
		synctest.Wait()
		if n := w.indi.count(site, dome+"."+domePark) - sent; n != 0 {
			t.Errorf("the dome was asked %d times within a minute of the restart, want none before the wait of 80 s ends", n)
		}
		w.until(time.Minute, "the trigger is not tried again", func() bool { return w.attempts() == 5 })
	})
}

// The dome's lock refuses the park while the mount is unparked. The mount
// parks from another client, and the dome does not wait for the end of
// its wait.
func TestARoofThatWaitsForAMountClosesWhenItParks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.ignoreTheWeather(observatory.MountKind, "east")
		w.readyTogether("east-tonight")
		w.weather("Alert")
		w.until(20*time.Minute, "the trigger is not tried 6 times", func() bool { return w.attempts() == 6 })
		time.Sleep(10 * time.Second)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.until(5*time.Second, "the dome does not close after the mount parked", func() bool {
			return w.indi.parked(site, dome, domePark) == "Ok PARK"
		})
	})
}

// A person stopped the dome while it closed. The rain goes on, and
// nothing moves the dome.
func TestAClosingTriggerIsNotTriedAfterItsMoveStarted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		sent := w.indi.count(site, dome+"."+domePark)
		time.Sleep(time.Hour)
		w.weather("Ok")
		time.Sleep(time.Hour)
		w.weather("Alert")
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count(site, dome+"."+domePark) - sent; n != 0 {
			t.Errorf("the dome was asked to move %d times after it stopped short, want none", n)
		}
	})
}

// Telescope west starts its session while the dome is closed for the rain.
// Its mount waits for the dome, and unparks after it.
func TestASecondTelescopeStartsInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.readyTogether("east-tonight")
		w.weather("Alert")
		w.domeIs(5*time.Minute, "Ok PARK")
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		time.Sleep(5 * time.Minute)
		w.weather("Ok")
		w.phase("west-tonight", observatory.ReservationReady, time.Hour)
	})
}

// A dome that stopped halfway can be over the telescope, so no mount
// unparks under it, not even for a new session.
func TestNoMountUnparksUnderADomeThatStoppedShort(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.unparksAtOnce("west")
		w.indi.preset(scope, mountPark, "PARK")
		w.readyTogether("east-tonight")
		w.indi.move(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.stopHalfway(site, dome, domePark)
		w.settle()
		w.weather("Ok")
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationFailed, time.Hour)
		w.wantFailed("west-tonight", observatory.StepActivation, "Mount west: state: Unparked: timed out after 10 min: "+
			"waiting for Dome lab to be looked at, because its condition MoveStopped is True")
		if got := w.indi.parked("west-telescope", scope, mountPark); got != "Ok PARK" {
			t.Errorf("the mount of telescope west is %q, want it parked", got)
		}
	})
}

// A session that starts in the rain waits with the roof closed, and
// opens it when the weather is safe.
func TestNothingOpensInTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.preset(dome, domePark, "PARK")
		w.indi.presetState("Weather Simulator", "SAFETY_STATUS", "Alert")
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) { spec["activation"] = []any{map[string]any{"state": "Unparked"}} })
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		for _, change := range w.indi.changes() {
			if strings.Contains(change, " UNPARK=On") {
				t.Errorf("the operator sent %q in the rain, want nothing that opens", change)
			}
		}
		r, _ := w.reservation("east-tonight")
		want := "Dome lab: waiting for WeatherStation lab Safe=False to end, because it closes Dome lab"
		if got := stepOf(r, observatory.StepActivation).Summary; got != want {
			t.Errorf("Activation = %q, want %q", got, want)
		}

		w.weather("Ok")
		w.phase("east-tonight", observatory.ReservationReady, 5*time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q in safe weather, want %q", got, "Ok UNPARK")
		}
	})
}

// The station reports nothing for a while in the middle of the rain. A
// person opened the roof in that time, and it is still the same rain, so
// the trigger does not close it again. The next rain does.
func TestASilenceInTheRainIsNotTheEndOfIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.weather("Alert")
		w.runEnds(observatory.DomeKind, "lab", "triggers[0]", 5*time.Minute)
		w.settle()
		w.weather("Idle")
		time.Sleep(time.Minute)
		w.openDome()
		w.weather("Alert")
		time.Sleep(5 * time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q after the station came back in the same rain, want %q", got, "Ok UNPARK")
		}

		w.weather("Ok")
		time.Sleep(time.Minute)
		w.weather("Alert")
		w.wantParked(site, dome, domePark)
	})
}

// The trigger's job fails before the park. The roof closes, and the job
// runs once.
func TestAFailedJobDoesNotKeepTheRoofOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			run := spec["triggers"].([]any)[0].(map[string]any)
			run["run"] = append([]any{map[string]any{"job": map[string]any{"image": "busybox:1.38.0", "command": []any{"false"}}}}, run["run"].([]any)...)
		})
		w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
		w.readyTogether("east-tonight")
		w.indi.refuse(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the trigger is not tried 3 times", func() bool { return w.attempts() == 3 })
		w.indi.accept(dome, domePark)
		w.wantParked(site, dome, domePark)
		if n := w.api.creates(jobsPath); n != 1 {
			t.Errorf("the job was created %d times, want once", n)
		}
		run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
		if run.State != observatory.StepFailed || !strings.Contains(run.Summary, "job") {
			t.Errorf("the run is %s %q, want it Failed for its job", run.State, run.Summary)
		}
	})
}

// The example closes the roof when the weather station has said nothing
// for five minutes. The operator does not do so by itself.
func TestTheRoofClosesWhenTheStationIsSilent(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		trigger bool
		want    string
	}{
		{"with a trigger on Unknown", true, "Ok PARK"},
		{"with no such trigger", false, "Ok UNPARK"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				if !c.trigger {
					w.amend(observatory.DomeKind, "lab", func(spec map[string]any) { spec["triggers"] = spec["triggers"].([]any)[:1] })
				}
				w.readyTogether("east-tonight")
				w.indi.hold("Weather Simulator", "CONNECTION")
				w.api.recreate("lab-weatherstation")
				time.Sleep(4 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
					t.Errorf("after 4 minutes of silence, DOME_PARK = %q, want %q", got, "Ok UNPARK")
				}
				time.Sleep(2 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got != c.want {
					t.Errorf("after 6 minutes of silence, DOME_PARK = %q, want %q", got, c.want)
				}
			})
		})
	}
}

// A person fixes what the job needs and sets the retry annotation on the
// dome. The whole run starts again, the job included.
func TestARetryOfAClosingTriggerRunsItsJobAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			run := spec["triggers"].([]any)[0].(map[string]any)
			run["run"] = append(run["run"].([]any), map[string]any{"job": map[string]any{"image": "busybox:1.38.0", "command": []any{"false"}}})
		})
		w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
		w.readyTogether("east-tonight")
		w.weather("Alert")
		w.until(10*time.Minute, "the trigger does not fail", func() bool {
			return lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]").State == observatory.StepFailed
		})
		time.Sleep(10 * time.Minute)
		if n := w.api.creates(jobsPath); n != 1 {
			t.Errorf("the job was created %d times before the retry, want once", n)
		}
		w.api.failJobs("", "")
		w.annotateRetry(observatory.DomeKind, "lab")
		w.until(time.Minute, "the trigger does not run again", func() bool {
			return lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]").State == observatory.StepDone
		})
	})
}

// The dome stopped short in the rain, and then a person opened it. That
// is their decision: MoveStopped clears, and the operator does not send
// the dome again for the same rain.
func TestARoofThatAPersonOpenedAfterItStoppedShortStaysOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.indi.still(dome, domePark)
		w.openDome()
		w.settle()
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Fatalf("MoveStopped = %q after a person moved the dome, want it cleared", got)
		}
		time.Sleep(10 * time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q, want %q, as the person left it", got, "Ok UNPARK")
		}
	})
}

// The dome stopped short while it opened, so the trigger cannot close it
// for the rain. It is not tried again until a person has looked, and the
// person's retry closes the dome.
func TestAClosingTriggerWaitsForAPersonToLookAtTheDome(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
		w.stopHalfway(site, dome, domePark)
		w.settle()
		w.weather("Alert")
		time.Sleep(30 * time.Minute)
		if n := w.attempts(); n != 1 {
			t.Errorf("the trigger was tried %d times while MoveStopped is True, want once", n)
		}
		w.indi.still(dome, domePark)
		w.annotateRetry(observatory.DomeKind, "lab")
		w.until(time.Minute, "the dome does not close after the person's retry", func() bool {
			return w.indi.parked(site, dome, domePark) == "Ok PARK"
		})
	})
}

// The mount's trigger unparks it after 20 minutes of safe weather, and
// that time ends while no operator runs. The rain starts then too. The
// new operator connects to the telescope before it connects to the
// observatory's server, and the stored condition still says that the
// weather is safe.
func TestANewOperatorUnparksNothingBeforeItHasReadTheWeather(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
				"when": map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe", "for": "20m"},
				"run":  []any{map[string]any{"state": "Unparked"}},
			})
		})
		w.ignoreTheWeather(observatory.DomeKind, "lab")
		w.readyTogether("east-tonight")
		w.weather("Alert")
		w.until(5*time.Minute, "the mount does not park", func() bool { return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" })
		w.settle()
		w.weather("Ok")
		time.Sleep(19 * time.Minute)
		w.halt()
		w.weather("Alert")
		time.Sleep(2 * time.Minute)
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		w.indi.listenLate(site, 8)
		w.start()
		time.Sleep(3 * time.Minute)
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
			t.Errorf("the mount was asked to move %d times in the rain, want none, because it was parked", n)
		}
	})
}

// The mount is unparked, and the next action of its activation fails or
// waits. sky is away too. The rain still parks the mount and closes the
// dome, before the reservation is Failed and after it.
func TestAnActivationThatStopsHalfwayClosesInTheRain(t *testing.T) {
	t.Parallel()
	failing := map[string]any{"job": map[string]any{"image": "busybox:1.38.0", "command": []any{"false"}}}
	waiting := map[string]any{"notify": "Look at the counterweight", "timeout": "20m",
		"requires": []any{map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"}}}
	for _, c := range []struct {
		name  string
		next  map[string]any
		after time.Duration
	}{
		{"an action failed", failing, 10 * time.Minute},
		{"an action waits", waiting, time.Minute},
		{"an action waited in vain", waiting, 30 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.unparksAtOnce("east")
				w.indi.preset(dome, domePark, "PARK")
				w.indi.preset(scope, mountPark, "PARK")
				w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
				w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
				w.amend(observatory.MountKind, "east", func(spec map[string]any) {
					spec["activation"] = append(spec["activation"].([]any), c.next)
				})
				w.sky.SetDown(true)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(10*time.Minute, "the mount does not unpark", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Ok UNPARK"
				})
				time.Sleep(c.after)
				w.weather("Alert")
				w.until(2*time.Minute, "the mount does not park and the dome does not close", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
				})
				w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
				time.Sleep(time.Hour)
				synctest.Wait()
				if mount, roof := w.indi.parked("east-telescope", scope, mountPark), w.indi.parked(site, dome, domePark); mount != "Ok PARK" || roof != "Ok PARK" {
					t.Errorf("the mount is %q and the dome is %q in the rain, want both parked", mount, roof)
				}
			})
		})
	}
}

// The operator restarts while the activation opens the dome, and it is
// raining already.
// The closing trigger can move the dome before the activation resumes,
// and the activation must not take the closed dome for one that stopped
// short.
func TestARestartWhileTheActivationOpensTheRoofIsNotAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
		w.weather("Alert")
		w.settle()
		w.halt()
		w.indi.still(dome, domePark)
		w.indi.setState(site, dome, domePark, "Ok")
		w.start()
		w.until(5*time.Minute, "the dome does not close", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		time.Sleep(5 * time.Minute)
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop: every move arrived", got)
		}
	})
}

// The mount parks, and a job after that fails. The dome's `after` waits
// for the end of the mount's run, not for its success.
func TestTheRoofClosesAfterAMountWhoseJobFailed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			run := spec["triggers"].([]any)[0].(map[string]any)
			run["run"] = append(run["run"].([]any), map[string]any{"job": map[string]any{"image": "busybox:1.38.0", "command": []any{"false"}}})
		})
		w.api.failJobs("BackoffLimitExceeded", "Job has reached the specified backoff limit")
		w.readyTogether("east-tonight")
		w.weather("Alert")
		w.until(time.Minute, "the dome does not close", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
	})
}

// The weather clears while the dome waits for a person. Its other trigger
// becomes due after 20 minutes, and opens the dome once the person has
// closed it from KStars, however long that takes.
func TestTheRoofOpensAfterAPersonLookedAtTheDome(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.indi.still(dome, domePark)
		w.weather("Ok")
		time.Sleep(2 * time.Hour)
		if got := w.moveStopped(observatory.DomeKind, "lab"); got != "True StoppedShort" {
			t.Fatalf("MoveStopped = %q, want True StoppedShort", got)
		}
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		w.until(5*time.Minute, "the dome does not open", func() bool { return w.indi.parked(site, dome, domePark) == "Ok UNPARK" })
	})
}

// The reservation that started the observatory ends in the rain, and the
// other one goes on. It is still the same rain, and a person has opened
// the roof since the trigger closed it.
func TestTheEndOfTheFirstReservationDoesNotCloseTheRoofAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.weather("Alert")
		w.runEnds(observatory.DomeKind, "lab", "triggers[0]", 5*time.Minute)
		w.settle()
		w.openDome()
		w.ignoreTheWeather(observatory.MountKind, "west")
		w.amend(observatory.MountKind, "west", func(spec map[string]any) { delete(spec, "activation") })
		w.indi.preset(scope, mountPark, "PARK")
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationReady, 10*time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		time.Sleep(5 * time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q after the first reservation ended, want %q, as the person left it", got, "Ok UNPARK")
		}
	})
}

// An activation that gave way asks for the device again at once. The
// closing trigger that waits for the device goes first.
func TestAClosingTriggerGoesBeforeTheRunThatGaveWay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRunRecords(newChangeNotifier(nil))
		asked := false
		activation := claim{label: "activation", yield: func(claim) { asked = true }}
		if err := r.acquire(t.Context(), "dome", activation, func(string) {}); err != nil {
			t.Fatal(err)
		}
		var order []string
		go func() {
			_ = r.acquire(t.Context(), "dome", claim{label: "rain", closing: true}, func(string) {})
			order = append(order, "rain")
			r.release("dome")
		}()
		synctest.Wait()
		if !asked {
			t.Error("the activation was not asked to give way")
		}
		r.release("dome")
		_ = r.acquire(t.Context(), "dome", activation, func(string) {})
		order = append(order, "activation")
		if got := strings.Join(order, ", "); got != "rain, activation" {
			t.Errorf("the runs had the device in the order %q, want %q", got, "rain, activation")
		}
	})
}
