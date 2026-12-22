package main

// Tests of the rain that comes while something still waits to open. A run
// that waits holds its resource, and the resource's park or close waits for
// that run, so the waiting run has to give up.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// needsSetUp is a `requires` on the SetUp of the observatory.
func needsSetUp() []any {
	return []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}
}

// onSafe is a trigger that runs after the weather has been good for a while.
func onSafe(run ...any) map[string]any {
	return map[string]any{"when": map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe", "status": "True", "for": "20m"}, "run": run}
}

func addTrigger(trigger map[string]any) func(map[string]any) {
	return func(spec map[string]any) {
		triggers, _ := spec["triggers"].([]any)
		spec["triggers"] = append(triggers, trigger)
	}
}

func (w *world) domeIs(limit time.Duration, want string) {
	w.t.Helper()
	w.until(limit, "DOME_PARK is not "+want, func() bool { return w.indi.parked(site, dome, domePark) == want })
}

// rainsOnce closes the dome for a shower, and waits until it is open again.
func (w *world) rainsOnce() {
	w.t.Helper()
	w.weather("Alert")
	w.domeIs(5*time.Minute, "Ok PARK")
	w.weather("Ok")
	w.domeIs(time.Hour, "Ok UNPARK")
	time.Sleep(20 * time.Second)
	w.settle()
}

// The run after the first shower still waits when the second one comes.
// The mount's own park, or a run that the dome's park comes after, waits
// for it.
func TestAWaitingRunGivesUpWhenTheRainComes(t *testing.T) {
	t.Parallel()
	mounts, domes := []any{map[string]any{"kind": "Mount"}}, []any{map[string]any{"kind": "Dome"}}
	cases := []struct {
		name string
		kind observatory.Kind
		// The trigger of object waits, because it needs the SetUp of the
		// observatory or something that waits for it.
		object, trigger, summary string
		prepare                  func(*world)
	}{
		{"an unpark that requires a SetUp", observatory.MountKind, "east", "triggers[2]", "state: Unparked: stopped waiting for Observatory lab SetUp=True", func(w *world) {
			w.amend(observatory.MountKind, "east", addTrigger(onSafe(map[string]any{"state": "Unparked", "after": domes, "requires": needsSetUp()})))
		}},
		{"an unpark with a long timeout", observatory.MountKind, "east", "triggers[2]", "state: Unparked: stopped waiting for Observatory lab SetUp=True", func(w *world) {
			w.amend(observatory.MountKind, "east", addTrigger(onSafe(map[string]any{"state": "Unparked", "after": domes, "requires": needsSetUp(), "timeout": "6h"})))
		}},
		{"a job after the unpark", observatory.MountKind, "east", "triggers[2]", "job: example/move-the-roof: stopped waiting for Observatory lab SetUp=True", func(w *world) {
			w.amend(observatory.MountKind, "east", addTrigger(onSafe(map[string]any{"state": "Unparked", "after": domes}, jobThatNeedsSetUp())))
		}},
		{"an unpark after a telescope whose job waits", observatory.MountKind, "east", "triggers[2]", "state: Unparked: stopped waiting for Telescope east", func(w *world) {
			job := jobThatNeedsSetUp()
			job["timeout"] = "6h"
			w.amend(observatory.TelescopeKind, "east", addTrigger(onSafe(job)))
			w.amend(observatory.MountKind, "east", addTrigger(onSafe(map[string]any{"state": "Unparked", "timeout": "6h",
				"after": append(domes, map[string]any{"kind": "Telescope", "name": "east"})})))
		}},
		{"a telescope whose job lays it flat before the dome closes", observatory.TelescopeKind, "east", "triggers[1]", "job: example/move-the-roof: stopped waiting for Observatory lab SetUp=True", func(w *world) {
			w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) {
				job := jobThatNeedsSetUp()
				job["timeout"] = "6h"
				spec["triggers"] = []any{map[string]any{
					"when": map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe", "status": "False"},
					"run":  []any{map[string]any{"job": map[string]any{"image": "example/lay-flat"}}},
				}, onSafe(job)}
			})
			w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
				park := spec["triggers"].([]any)[0].(map[string]any)["run"].([]any)[0].(map[string]any)
				park["after"] = append(mounts, map[string]any{"kind": "Telescope", "name": "east"})
			})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
				c.prepare(w)
				w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
				w.rainsOnce()

				w.weather("Alert")
				w.domeIs(time.Minute, "Ok PARK")
				w.settle()
				run := lastRun(t, w, c.kind, c.object, c.trigger)
				if run.State != observatory.StepFailed || !strings.Contains(run.Summary, c.summary) || !strings.Contains(run.Summary, "Safe=False") {
					t.Errorf("the run that waited is %s %q, want it Failed, with %q and the run that it held up", run.State, run.Summary, c.summary)
				}

				// The good weather after the rain is a new transition.
				w.sky.SetDown(false)
				w.weather("Ok")
				w.until(time.Hour, "the run does not end well after the rain", func() bool {
					return lastRun(t, w, c.kind, c.object, c.trigger).State == observatory.StepDone
				})
			})
		})
	}
}

// The mount unparks when a person has set the telescope up, and only in
// good weather. The rain passes, and the SetUp has no new transition, so
// the run starts again only when a person asks for it.
func TestARunThatGaveUpStartsAgainWithTheRetryAnnotation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			delete(spec, "activation")
			addTrigger(map[string]any{
				"when": map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"},
				"run": []any{map[string]any{"state": "Unparked", "timeout": "6h",
					"requires": []any{map[string]any{"kind": "Telescope", "name": "west", "type": "SetUp"}}}},
			})(spec)
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		time.Sleep(time.Minute)
		w.weather("Alert")
		w.domeIs(time.Minute, "Ok PARK")
		w.weather("Ok")
		w.setUp(observatory.TelescopeKind, "west", true, time.Time{})
		time.Sleep(time.Hour)
		synctest.Wait()
		if run := lastRun(t, w, observatory.MountKind, "east", "triggers[2]"); run.State != observatory.StepFailed {
			t.Errorf("after the rain, the run is %s %q, want it Failed still", run.State, run.Summary)
		}
		w.annotateRetry(observatory.MountKind, "east")
		w.until(time.Minute, "the retry does not unpark the mount", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok UNPARK"
		})
	})
}

// The dome's park waits for the mounts. Another run that closes the dome
// waits behind it, and that is no reason to give the park up.
func TestAParkThatWaitsForTheMountsDoesNotGiveUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.DomeKind, "lab", addTrigger(map[string]any{
			"when": map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp", "status": "False"},
			"run":  []any{map[string]any{"state": "Parked", "after": []any{map[string]any{"kind": "Mount"}}}},
		}))
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.indi.move(scope, mountPark)
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.weather("Alert")
		time.Sleep(time.Minute)
		w.setUp(observatory.ObservatoryKind, "lab", false, time.Time{})
		time.Sleep(time.Minute)
		synctest.Wait()
		if behind := lastRun(t, w, observatory.DomeKind, "lab", "triggers[3]"); behind.State != observatory.StepPending {
			t.Errorf("the second run is %s %q, want it Pending behind the first", behind.State, behind.Summary)
		}
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		if run := w.runEnds(observatory.DomeKind, "lab", "triggers[0]", time.Minute); run.State != observatory.StepDone {
			t.Errorf("the dome's park is %s %q, want Done", run.State, run.Summary)
		}
	})
}

// An activation action requires a SetUp whose night the operator doesn't
// know. Nothing starts before sky answers, so no mount is unparked with its
// activation stuck and its triggers off.
func TestASessionWaitsForTheNightOfAnActivationsSetUp(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		kind observatory.Kind
		// object is the resource whose activation has the job.
		object string
		step   observatory.StepName
	}{
		{"a mount", observatory.MountKind, "east", observatory.StepRequires},
		{"the telescope", observatory.TelescopeKind, "east", observatory.StepRequires},
		{"the dome", observatory.DomeKind, "lab", observatory.StepWait},
		{"the observatory", observatory.ObservatoryKind, "lab", observatory.StepWait},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
				w.amend(c.kind, c.object, func(spec map[string]any) {
					activation, _ := spec["activation"].([]any)
					spec["activation"] = append(activation, jobThatNeedsSetUp())
				})
				w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				time.Sleep(time.Hour)
				synctest.Wait()
				r, _ := w.reservation("east-tonight")
				want := "Waiting for Observatory lab SetUp=True, which is True, but sky doesn't answer when it expires"
				if step := stepOf(r, c.step); step.State != observatory.StepRunning || !strings.HasPrefix(step.Summary, want) || w.telescopeTouched() {
					t.Errorf("%s = %s %q and the INDI changes are %v, want it to wait with %q and an untouched telescope", c.step, step.State, step.Summary, w.indi.changes(), want)
				}
				w.sky.SetDown(false)
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
			})
		})
	}
}

// The night ended while the operator didn't know it, so the session does
// not start in the morning.
func TestASessionThatWaitedForSkyPastTheDawnDoesNotStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["activation"] = append(spec["activation"].([]any), jobThatNeedsSetUp())
		})
		w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
		dawn := labDawn(time.Now())
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(12 * time.Hour)
		w.sky.SetDown(false)
		r := w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
		if got, want := stepOf(r, observatory.StepRequires).Summary, "Dawn came at "+dawn.Format(time.RFC3339); !strings.HasPrefix(got, want) || w.telescopeTouched() {
			t.Errorf("Requires summary = %q, want it to start with %q and an untouched telescope", got, want)
		}
	})
}

// A SetUp that nobody wrote does not hold up the session. The action waits
// for it instead, so a person can confirm it while the equipment starts.
func TestASessionDoesNotWaitForTheSetUpOfAnActivation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.amend(observatory.MountKind, "east", func(spec map[string]any) {
			spec["activation"] = append(spec["activation"].([]any), jobThatNeedsSetUp())
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(5*time.Minute, "the activation does not begin", func() bool {
			r, _ := w.reservation("east-tonight")
			return stepOf(r, observatory.StepActivation).State == observatory.StepRunning
		})
	})
}

// The telescope's job in the rain waits for the mount to park, and the
// dome's park waits for the job. Another run of the telescope that can be
// for closing does not end that wait.
func TestAJobForTheRainKeepsWaitingForTheMount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		job := func(image string) map[string]any {
			return map[string]any{"job": map[string]any{"image": image}}
		}
		layFlat := job("example/lay-flat")
		layFlat["after"] = []any{map[string]any{"kind": "Mount"}}
		w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) {
			spec["triggers"] = []any{
				map[string]any{"when": map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe", "status": "False"}, "run": []any{layFlat}},
				map[string]any{"when": map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp", "status": "False"}, "run": []any{job("example/tell")}},
			}
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.indi.move(scope, mountPark)
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.weather("Alert")
		time.Sleep(time.Minute)
		w.setUp(observatory.ObservatoryKind, "lab", false, time.Time{})
		time.Sleep(time.Minute)
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		if run := w.runEnds(observatory.TelescopeKind, "east", "triggers[0]", time.Minute); run.State != observatory.StepDone {
			t.Errorf("the job for the rain is %s %q, want Done", run.State, run.Summary)
		}
	})
}
