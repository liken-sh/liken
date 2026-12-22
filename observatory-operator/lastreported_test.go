package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// unparksUnderAnOpenDome adds a trigger to the Mount that unparks it when
// the dome's shutter opens.
func (w *world) unparksUnderAnOpenDome(when map[string]any) {
	w.amend(observatory.MountKind, "east", func(spec map[string]any) {
		condition := map[string]any{"kind": "Dome", "name": "lab", "type": "Open", "status": "True"}
		for k, v := range when {
			condition[k] = v
		}
		spec["triggers"] = append(spec["triggers"].([]any), map[string]any{"when": condition, "run": []any{map[string]any{"state": "Unparked"}}})
	})
}

// back ends what loseNode began: the node reports again.
func (w *world) back(pod string) {
	w.indi.mu.Lock()
	delete(w.indi.lost, pod)
	w.indi.mu.Unlock()
	w.api.setPodReady(pod)
}

func (w *world) lastReported(kind observatory.Kind, name string) []string {
	w.t.Helper()
	object, _ := decode[deviceObject](w.t, w.api, kindCollection(kind), name)
	var out []string
	for _, s := range object.Status.LastReported {
		out = append(out, s.Type+"="+string(s.Status))
	}
	return out
}

// A person parked the mount, which a trigger unparked when the dome opened.
// The operator loses the dome for a moment, and the dome is as open as it
// was. That is no reason to unpark the mount again.
func TestAConditionThatComesBackTheSameStartsNoTrigger(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(w *world){
		"the node was silent": func(w *world) {
			w.indi.loseNode("lab-dome")
			time.Sleep(20 * time.Second)
			w.back("lab-dome")
		},
		"the node was silent and the operator restarted": func(w *world) {
			w.indi.loseNode("lab-dome")
			time.Sleep(20 * time.Second)
			w.restart()
			time.Sleep(20 * time.Second)
			w.back("lab-dome")
		},
		"the node went silent while the operator was down": func(w *world) {
			w.halt()
			w.indi.loseNode("lab-dome")
			w.start()
			time.Sleep(time.Minute)
			w.back("lab-dome")
		},
		"the connection was cut":     func(w *world) { w.indi.cut(site) },
		"the driver restarted":       func(w *world) { w.api.recreate("lab-dome") },
		"the server's pod restarted": func(w *world) { w.api.recreate(site) },
		"an operator without lastReported was upgraded meanwhile": func(w *world) {
			w.indi.loseNode("lab-dome")
			time.Sleep(20 * time.Second)
			w.halt()
			w.amendStatus(observatory.DomeKind, "lab", func(status map[string]any) { delete(status, "lastReported") })
			w.start()
			time.Sleep(20 * time.Second)
			w.back("lab-dome")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.unparksUnderAnOpenDome(nil)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
				time.Sleep(time.Minute)
				w.settle()
				w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
				time.Sleep(time.Minute)
				opened := w.conditionOn(observatory.DomeKind, "lab", observatory.ConditionOpen)
				sent := w.indi.count("east-telescope", scope+"."+mountPark)
				// A driver that starts again finds the shutter as it is.
				w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_OPEN")
				lose(w)
				time.Sleep(3 * time.Minute)
				w.settle()
				if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
					t.Errorf("the mount got %d changes, want none", n)
				}
				if now := w.conditionOn(observatory.DomeKind, "lab", observatory.ConditionOpen); now.Status != opened.Status {
					t.Errorf("Open = %q, want %q", now.Status, opened.Status)
				}
				if left := w.lastReported(observatory.DomeKind, "lab"); len(left) > 0 {
					t.Errorf("lastReported = %q while the dome reports, want none", left)
				}
			})
		})
	}
}

// While the dome is silent, its status keeps what it reported last, and
// nothing reads that as the dome's state.
func TestALastReportedConditionSatisfiesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
				"when": map[string]any{"kind": "Dome", "name": "lab", "type": "Ready", "status": "False"},
				"run": []any{map[string]any{"state": "Unparked", "timeout": "30m",
					"requires": []any{map[string]any{"kind": "Dome", "name": "lab", "type": "Open"}}}}})
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		w.indi.loseNode("lab-dome")
		time.Sleep(10 * time.Minute)
		if got, want := w.lastReported(observatory.DomeKind, "lab"), []string{"Open=True", "Parked=False"}; !slices.Equal(got, want) {
			t.Errorf("lastReported = %q, want %q", got, want)
		}
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
			t.Errorf("the mount got %d changes under a silent dome, want none", n)
		}
		w.back("lab-dome")
		w.until(time.Minute, "the mount does not unpark", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok UNPARK"
		})
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		if got := w.lastReported(observatory.DomeKind, "lab"); len(got) > 0 {
			t.Errorf("lastReported = %q after the session, want none", got)
		}
	})
}

// The dome's shutter moved while nobody could read it. Its condition comes
// back with another status, so the mount's closing trigger runs. When the
// shutter is as it was, the trigger does not run a second time.
func TestAConditionThatChangedInTheGapStartsItsTriggerOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
				"when": map[string]any{"kind": "Dome", "name": "lab", "type": "Open", "status": "False"},
				"run":  []any{map[string]any{"state": "Parked"}}})
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		w.indi.loseNode("lab-dome")
		time.Sleep(20 * time.Second)
		w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
		w.back("lab-dome")
		w.until(time.Minute, "the mount does not park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK"
		})
		for range 2 {
			w.indi.loseNode("lab-dome")
			time.Sleep(20 * time.Second)
			w.back("lab-dome")
			time.Sleep(time.Minute)
		}
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 1 {
			t.Errorf("the mount got %d changes, want one for the shutter that closed", n)
		}
	})
}

// The dome closed and reported it, then went silent, and is open when it
// is back. It opened again, so the mount unparks again.
func TestAConditionThatReportedAnotherStatusBeforeTheGapStartsItsTrigger(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			w := startWorld(t)
			w.unparksUnderAnOpenDome(nil)
			w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
			w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
			time.Sleep(time.Minute)
			w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
			w.settle()
			w.indi.loseNode("lab-dome")
			time.Sleep(20 * time.Second)
			if restart {
				w.restart()
			}
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_OPEN", "Ok")
			w.back("lab-dome")
			w.until(2*time.Minute, "the mount does not unpark", func() bool {
				return w.indi.parked("east-telescope", scope, mountPark) == "Ok UNPARK"
			})
		})
	}
}

// The gap falls into the period of a trigger's `for`, and the operator
// restarts in it. The trigger runs once, when the period is over.
func TestAGapDoesNotStopATriggersPeriod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.unparksUnderAnOpenDome(map[string]any{"for": "20m"})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		time.Sleep(10 * time.Minute)
		w.indi.loseNode("lab-dome")
		time.Sleep(20 * time.Second)
		w.restart()
		time.Sleep(20 * time.Second)
		w.back("lab-dome")
		time.Sleep(5 * time.Minute)
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
			t.Errorf("the mount got %d changes before the 20 minutes were over, want none", n)
		}
		time.Sleep(15 * time.Minute)
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 1 {
			t.Errorf("the mount got %d changes after the 20 minutes, want one", n)
		}
	})
}

// Two triggers of the mount run for the same transition, one after the
// other. The dome goes silent while the first one waits. The second one
// still runs, and it unparks the mount only once the dome is back.
func TestARunThatWaitsItsTurnOutlastsAGap(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
				"when": map[string]any{"kind": "Dome", "name": "lab", "type": "Open", "status": "True"},
				"run": []any{map[string]any{"notify": "Look at the counterweight", "timeout": "1h",
					"requires": []any{map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"}}}}})
		})
		w.unparksUnderAnOpenDome(map[string]any{"for": "1m"})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(2 * time.Minute)
		if got := lastRun(t, w, observatory.MountKind, "east", "triggers[3]"); got.State != observatory.StepPending {
			t.Fatalf("the second run is %s %q, want Pending", got.State, got.Summary)
		}
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		w.indi.loseNode("lab-dome")
		time.Sleep(time.Minute)
		if got := w.lastReported(observatory.DomeKind, "lab"); !slices.Contains(got, "Open=True") {
			t.Fatalf("lastReported = %q, want Open in it", got)
		}
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		time.Sleep(time.Minute)
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
			t.Errorf("the mount got %d changes under a silent dome, want none", n)
		}
		if got := lastRun(t, w, observatory.MountKind, "east", "triggers[3]"); got.State != observatory.StepRunning || !strings.Contains(mustJSON(got.Actions), "Waiting for Dome lab to report Open") {
			t.Errorf("the second run is %s %s, want Running, and that it waits for the dome", got.State, mustJSON(got.Actions))
		}
		w.back("lab-dome")
		w.until(time.Minute, "the mount does not unpark", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok UNPARK"
		})
		w.settle()
		if got := lastRun(t, w, observatory.MountKind, "east", "triggers[3]"); got.State != observatory.StepDone {
			t.Errorf("the second run is %s %q, want Done", got.State, got.Summary)
		}
	})
}

// The mount's driver went away before it answered an unpark, and it rains.
// The dome can't close over that mount. When the mount is back, as parked
// as it was, the dome closes at once and doesn't wait for its next try.
func TestTheDomeClosesAsSoonAsAParkedMountIsBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := sendsTheUnpark(t, slowMount)
		w.api.setPodUnready("east-mount")
		w.weather("Alert")
		w.until(5*time.Hour, "the dome's closing trigger does not fail several times", func() bool {
			run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
			return run.Attempts >= 6 && run.State == observatory.StepFailed
		})
		w.indi.release(scope, mountPark)
		w.api.setPodReady("east-mount")
		w.domeIs(20*time.Second, "Ok PARK")
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop", got)
		}
	})
}

// startsWithoutAPosition recreates the dome's driver, whose shutter names
// no position at first. what happens before the shutter is Open again.
func (w *world) startsWithoutAPosition(what func()) {
	w.t.Helper()
	w.indi.preset(dome, "DOME_SHUTTER", "NONE")
	w.api.recreate("lab-dome")
	w.until(2*time.Minute, "the shutter is not defined", func() bool { return w.indi.state(site, dome, "DOME_SHUTTER") != "" })
	what()
	w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_OPEN", "Ok")
	time.Sleep(time.Minute)
}

// A person parked the mount, and the dome's driver starts again. A driver
// that doesn't know the position of the shutter yet reports no change. A
// driver that reports another state, such as a shutter that moves, does.
func TestADriverThatStartsWithoutAPositionChangedNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		start func(w *world)
		want  string
	}{
		{"for 3 seconds", func(w *world) { w.startsWithoutAPosition(func() { time.Sleep(3 * time.Second) }) }, "Ok PARK"},
		{"and starts three times", func(w *world) {
			for range 3 {
				w.startsWithoutAPosition(func() { time.Sleep(3 * time.Second) })
			}
		}, "Ok PARK"},
		{"and starts again before it knows it", func(w *world) {
			w.startsWithoutAPosition(func() {
				time.Sleep(3 * time.Second)
				w.indi.loseNode("lab-dome")
				time.Sleep(20 * time.Second)
				w.back("lab-dome")
				time.Sleep(3 * time.Second)
			})
		}, "Ok PARK"},
		{"and the operator restarts", func(w *world) {
			w.startsWithoutAPosition(func() { time.Sleep(3 * time.Second); w.restart(); time.Sleep(20 * time.Second) })
		}, "Ok PARK"},
		{"and the shutter moves", func(w *world) {
			w.startsWithoutAPosition(func() {
				w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_OPEN", "Busy")
				time.Sleep(3 * time.Second)
			})
		}, "Ok UNPARK"},
		{"and the shutter is closed", func(w *world) {
			w.startsWithoutAPosition(func() {
				time.Sleep(3 * time.Second)
				w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
				time.Sleep(3 * time.Second)
			})
		}, "Ok UNPARK"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.unparksUnderAnOpenDome(nil)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
				time.Sleep(time.Minute)
				w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
				time.Sleep(time.Minute)
				c.start(w)
				time.Sleep(2 * time.Minute)
				w.settle()
				if got := w.indi.parked("east-telescope", scope, mountPark); got != c.want {
					t.Errorf("TELESCOPE_PARK = %q, want %q", got, c.want)
				}
				if left := w.lastReported(observatory.DomeKind, "lab"); len(left) > 0 {
					t.Errorf("lastReported = %q while the dome reports, want none", left)
				}
			})
		})
	}
}

// losesTheDomeFirst starts a run that unparks the mount under an open
// dome. The run waits for a person until the dome is silent, and then for
// the dome.
func losesTheDomeFirst(t *testing.T) *world {
	t.Helper()
	w := startWorld(t)
	w.amend(observatory.MountKind, "east", func(spec map[string]any) {
		spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
			"when": map[string]any{"kind": "Dome", "name": "lab", "type": "Open", "status": "True"},
			"run": []any{map[string]any{"state": "Unparked", "timeout": "1h",
				"requires": []any{map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"}}}}})
	})
	w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
	w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
	w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
	time.Sleep(time.Minute)
	w.indi.loseNode("lab-dome")
	time.Sleep(20 * time.Second)
	w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
	time.Sleep(time.Minute)
	synctest.Wait()
	run := lastRun(t, w, observatory.MountKind, "east", "triggers[2]")
	if run.State != observatory.StepRunning || !strings.Contains(mustJSON(run.Actions), "Waiting for Dome lab to report Open") {
		t.Fatalf("the mount's run is %s %s, want Running, and that it waits for the dome", run.State, mustJSON(run.Actions))
	}
	return w
}

// The dome comes back with another status, so the event of the run that
// waited for it is over.
func TestAMountDoesNotUnparkForADomeThatComesBackClosed(t *testing.T) {
	t.Parallel()
	for name, back := range map[string]func(w *world){
		"closed": func(w *world) {
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
			w.back("lab-dome")
		},
		"closing": func(w *world) {
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Busy")
			w.back("lab-dome")
		},
		"closed, after a restart in the gap": func(w *world) {
			w.restart()
			time.Sleep(20 * time.Second)
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
			w.back("lab-dome")
		},
		"closed, while no operator runs": func(w *world) {
			w.halt()
			w.indi.reports(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE", "Ok")
			w.back("lab-dome")
			w.start()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := losesTheDomeFirst(t)
				sent := w.indi.count("east-telescope", scope+"."+mountPark)
				back(w)
				time.Sleep(5 * time.Minute)
				w.settle()
				if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
					t.Errorf("the mount got %d changes, want none", n)
				}
				if run := lastRun(t, w, observatory.MountKind, "east", "triggers[2]"); run.State != observatory.StepSkipped || !strings.Contains(run.Summary, "Dome lab Open is no longer True") {
					t.Errorf("the mount's run is %s %q, want Skipped, because the dome is no longer open", run.State, run.Summary)
				}
			})
		})
	}
}

// A trigger of telescope east waits for a mount of telescope west, whose
// reservation ends. Nobody will read that mount again.
func TestARunDoesNotWaitForADeviceWhoseSessionEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["triggers"] = append(spec["triggers"].([]any), map[string]any{
				"when": map[string]any{"kind": "Mount", "name": "west", "type": "Parked", "status": "True"},
				"run": []any{map[string]any{"state": "Unparked", "timeout": "1h",
					"requires": []any{map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"}}}}})
		})
		w.readyTogether("east-tonight", "west-tonight")
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.indi.ask("west-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(time.Minute)
		w.endIn("west-tonight", "west", time.Second)
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		sent := w.indi.count("east-telescope", scope+"."+mountPark)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		time.Sleep(time.Minute)
		w.settle()
		if n := w.indi.count("east-telescope", scope+"."+mountPark) - sent; n != 0 {
			t.Errorf("the mount got %d changes, want none", n)
		}
		if run := lastRun(t, w, observatory.MountKind, "east", "triggers[2]"); run.State != observatory.StepSkipped || !strings.Contains(run.Summary, "no session has Mount west any more") {
			t.Errorf("the mount's run is %s %s, want Skipped", run.State, mustJSON(run.Actions))
		}
	})
}

// The rain closes the dome while the state of the dome or of its parked
// mount can't be read, or while a driver names no position.
func TestTheRainClosesTheDomeWhileAConditionIsMissing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		lose func(w *world)
		// back is nil when the dome closes without the device.
		back func(w *world)
	}{
		{"the dome is silent and comes back", func(w *world) { w.indi.loseNode("lab-dome") }, func(w *world) { w.back("lab-dome") }},
		{"the shutter has no position", func(w *world) {
			w.indi.preset(dome, "DOME_SHUTTER", "NONE")
			w.api.recreate("lab-dome")
			w.until(2*time.Minute, "the shutter is not defined", func() bool { return w.indi.state(site, dome, "DOME_SHUTTER") != "" })
		}, nil},
		{"the parked mount is silent", func(w *world) { w.losesTheMount() }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.unparksUnderAnOpenDome(nil)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
				time.Sleep(time.Minute)
				w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
				w.settle()
				c.lose(w)
				time.Sleep(20 * time.Second)
				w.weather("Alert")
				time.Sleep(time.Second)
				if c.back != nil {
					c.back(w)
				}
				w.domeIs(15*time.Second, "Ok PARK")
			})
		})
	}
}
