package main

// Tests of the operator while sky, the container that computes when a
// night ends, gives no answer. A closing must work as on any night, and
// nothing may start that depends on a dawn that the operator doesn't know.
//
// The default night of the fake sky ends at 10:27 UTC, and the bubble's
// clock starts at midnight UTC.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

func (w *world) observatoryNow() observatory.Observatory {
	w.t.Helper()
	site, _ := decode[observatory.Observatory](w.t, w.api, kindCollection(observatory.ObservatoryKind), "lab")
	return site
}

func (w *world) nightKnown(want observatory.ConditionStatus, reason string) observatory.Condition {
	w.t.Helper()
	var c observatory.Condition
	w.until(2*time.Minute, "NightKnown is not "+string(want)+" "+reason, func() bool {
		c = w.conditionOn(observatory.ObservatoryKind, "lab", observatory.ConditionNightKnown)
		return c.Status == want && c.Reason == reason
	})
	return c
}

func (w *world) isSetUp(kind observatory.Kind, name string) observatory.Condition {
	w.t.Helper()
	synctest.Wait()
	return w.conditionOn(kind, name, observatory.ConditionSetUp)
}

// The status shows the end of the night, and moves to the next night when
// one ends, with no other change to wake the operator.
func TestTheObservatoryShowsWhenItsNightEnds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		for range 2 {
			w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
			dawn, night := labDawn(time.Now()), w.observatoryNow().Status.Night
			if night == nil || !night.EndTime.Equal(dawn) || !night.NoonTime.Before(time.Now()) {
				t.Fatalf("status.night at %s = %+v, want the end %s and a noon before now", time.Now(), night, dawn)
			}
			time.Sleep(time.Until(dawn) + 14*time.Hour)
			synctest.Wait()
		}
		if got := w.eventsWith(observatory.ObservatoryKind, "lab", observatory.ReasonNightAnswered); len(got) != 1 {
			t.Errorf("Events = %v, want one, because the condition stayed True", got)
		}
	})
}

// The operator starts while sky is absent. It says so, a person's SetUp
// stays, and the reservation that needs that SetUp waits. A reservation
// that depends on no dawn starts. Once sky is there, the first one starts
// too.
func TestAnOperatorWithoutSky(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		w.require(observatory.TelescopeKind, "east", setUpRequired)
		w.require(observatory.TelescopeKind, "west", map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe"})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationReady, 10*time.Minute)
		time.Sleep(3 * time.Hour)
		synctest.Wait()

		r, _ := w.reservation("east-tonight")
		step := stepOf(r, observatory.StepRequires)
		if step.State != observatory.StepRunning || !strings.HasPrefix(step.Summary, "Waiting for Telescope east SetUp=True, which is True, but sky doesn't answer when it expires") {
			t.Errorf("Requires = %s %q, want Running and why it waits", step.State, step.Summary)
		}
		if w.telescopeTouched() {
			t.Errorf("the telescope's server ran: %v", w.indi.changes())
		}
		if c := w.isSetUp(observatory.TelescopeKind, "east"); c.Status != observatory.ConditionTrue || !w.setUpExpiryTime(observatory.TelescopeKind, "east").IsZero() {
			t.Errorf("SetUp = %+v with the expiry %s, want True with none", c, w.setUpExpiryTime(observatory.TelescopeKind, "east"))
		}

		w.sky.SetDown(false)
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
		if got, want := w.setUpExpiryTime(observatory.TelescopeKind, "east"), labDawn(time.Now()); !got.Equal(want) {
			t.Errorf("setUpExpiryTime = %s, want %s", got, want)
		}
	})
}

// An Observatory that never had an answer says that sky is away, once, and
// an operator that starts a moment before sky says nothing.
func TestNightKnownSaysThatSkyDoesNotAnswer(t *testing.T) {
	cases := []struct {
		name   string
		away   time.Duration
		status observatory.ConditionStatus
		events int
	}{
		{"for an hour", time.Hour, observatory.ConditionFalse, 1},
		{"for five seconds", 5 * time.Second, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
				time.Sleep(c.away)
				synctest.Wait()
				known := w.conditionOn(observatory.ObservatoryKind, "lab", observatory.ConditionNightKnown)
				if known.Status != c.status || (c.status != "" && !strings.Contains(known.Message, "connection refused")) {
					t.Errorf("NightKnown = %+v, want the status %q with the error", known, c.status)
				}
				if got := w.eventsWith(observatory.ObservatoryKind, "lab", observatory.ReasonSkyNoAnswer); len(got) != c.events {
					t.Errorf("Events = %v, want %d", got, c.events)
				}
				w.sky.SetDown(false)
				w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
			})
		})
	}
}

// sky goes away while a session runs on a SetUp. The rain still closes the
// observatory at once, and the SetUp still expires at the dawn that the
// operator knew.
func TestRainClosesUpWhileSkyIsAway(t *testing.T) {
	cases := []struct {
		name string
		away func(*world)
	}{
		{"down", func(w *world) { w.sky.SetDown(true) }},
		{"slow", func(w *world) { w.sky.SetDelay(24 * time.Hour) }},
		{"down across an operator restart", func(w *world) {
			w.sky.SetDown(true)
			w.restart()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.require(observatory.TelescopeKind, "east", setUpRequired)
				w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
				dawn := labDawn(time.Now())
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)

				c.away(w)
				time.Sleep(time.Hour)
				w.weather("Alert")
				dome := w.runEnds(observatory.DomeKind, "lab", "triggers[0]", time.Minute)
				if dome.State != observatory.StepDone || !w.indi.sentBefore("east-telescope Telescope Simulator.TELESCOPE_PARK PARK=On", "lab-observatory Dome Simulator.DOME_PARK PARK=On") {
					t.Errorf("the dome's run is %s %q after %v, want the mount and then the dome parked", dome.State, dome.Summary, w.indi.changes())
				}

				time.Sleep(time.Until(dawn) - time.Minute)
				if c := w.isSetUp(observatory.TelescopeKind, "east"); c.Status != observatory.ConditionTrue {
					t.Errorf("SetUp before dawn = %+v, want True", c)
				}
				time.Sleep(time.Minute + 2*statusWindow)
				if c := w.isSetUp(observatory.TelescopeKind, "east"); c.Reason != observatory.ReasonExpired {
					t.Errorf("SetUp after dawn = %+v, want Expired", c)
				}
				w.nightKnown(observatory.ConditionFalse, observatory.ReasonSkyNoAnswer)
			})
		})
	}
}

// A reservation that waits when sky and the operator go away still ends at
// its dawn, because the night is in the Observatory's status.
func TestAWaitEndsAtTheStoredDawn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.require(observatory.TelescopeKind, "east", setUpRequired)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.stepWaits("east-tonight", observatory.StepRequires, "Waiting for Telescope east SetUp=True")
		w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
		dawn := labDawn(time.Now())
		w.sky.SetDown(true)
		w.halt()
		time.Sleep(time.Until(dawn) + time.Hour)
		// A person sets the telescope up in the morning, for the next night.
		w.setUp(observatory.TelescopeKind, "east", true, time.Now().Add(20*time.Hour))
		w.start()

		r := w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
		if got, want := stepOf(r, observatory.StepRequires).Summary, "Dawn came at "+dawn.Format(time.RFC3339); !strings.HasPrefix(got, want) {
			t.Errorf("Requires summary = %q, want it to start with %q", got, want)
		}
		if w.telescopeTouched() {
			t.Errorf("the telescope's server ran: %v", w.indi.changes())
		}
	})
}

// sky is away from before a SetUp until after the dawn. The requirement is
// met in the daytime while the operator doesn't know that the night is
// over, so the telescope must stay off, and the answer ends the wait.
func TestAWaitThatOutlastedAnUnknownDawnStartsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.require(observatory.TelescopeKind, "east", map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe"})
		w.setUp(observatory.TelescopeKind, "west", true, time.Time{})
		dawn := labDawn(time.Now())
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationReady, 10*time.Minute)
		w.weather("Alert")
		w.until(time.Minute, "the WeatherStation is not unsafe", func() bool {
			return w.conditionOn(observatory.WeatherStationKind, "lab", observatory.ConditionSafe).Status == observatory.ConditionFalse
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(12 * time.Hour)
		w.weather("Ok")
		time.Sleep(time.Hour)
		synctest.Wait()
		r, _ := w.reservation("east-tonight")
		if step := stepOf(r, observatory.StepRequires); step.State != observatory.StepRunning || !strings.HasPrefix(step.Summary, "Waiting for sky to say when this night ends. ") || w.telescopeTouched() {
			t.Errorf("Requires = %s %q and the INDI changes are %v, want a wait for sky and an untouched telescope", step.State, step.Summary, w.indi.changes())
		}
		if c := w.isSetUp(observatory.TelescopeKind, "west"); c.Status != observatory.ConditionTrue {
			t.Errorf("SetUp of west = %+v, want True while its dawn is unknown", c)
		}

		w.sky.SetDown(false)
		r = w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
		if got, want := stepOf(r, observatory.StepRequires).Summary, "Dawn came at "+dawn.Format(time.RFC3339); !strings.HasPrefix(got, want) || w.telescopeTouched() {
			t.Errorf("Requires summary = %q, want it to start with %q and an untouched telescope", got, want)
		}
		time.Sleep(2 * statusWindow)
		if c := w.isSetUp(observatory.TelescopeKind, "west"); c.Reason != observatory.ReasonExpired {
			t.Errorf("SetUp of west = %+v, want Expired", c)
		}
	})
}

// Each trigger of the dome requires a SetUp whose dawn the operator doesn't
// know. The rain still closes the dome at once. The dome opens again only
// when sky answers that the night goes on.
func TestADomeClosesButDoesNotOpenAgainWithoutSky(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			for _, trigger := range spec["triggers"].([]any) {
				action := trigger.(map[string]any)["run"].([]any)[0].(map[string]any)
				action["requires"] = []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}
				action["timeout"] = "2h"
			}
		})
		w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.weather("Alert")
		if closed := w.runEnds(observatory.DomeKind, "lab", "triggers[0]", time.Minute); closed.State != observatory.StepDone {
			t.Errorf("the closing is %s %q, want Done", closed.State, closed.Summary)
		}

		w.weather("Ok")
		time.Sleep(time.Hour)
		synctest.Wait()
		opening := lastRun(t, w, observatory.DomeKind, "lab", "triggers[2]").Actions[0]
		if opening.State != observatory.StepRunning || !strings.Contains(opening.Summary, "Waiting for Observatory lab SetUp=True, which is True, but sky doesn't answer when it expires") {
			t.Errorf("the opening is %s %q, want it to wait for sky", opening.State, opening.Summary)
		}
		w.sky.SetDown(false)
		if opened := w.runEnds(observatory.DomeKind, "lab", "triggers[2]", 2*time.Minute); opened.State != observatory.StepDone {
			t.Errorf("the opening is %s %q after sky answered, want Done", opened.State, opened.Summary)
		}
	})
}

// jobThatNeedsSetUp is a job action that requires a person's SetUp.
func jobThatNeedsSetUp() map[string]any {
	return map[string]any{"job": map[string]any{"image": "example/move-the-roof"},
		"requires": []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}}
}

// A job can move a roof that has no driver, and the operator can't tell
// which way. The condition of its trigger tells: bad weather closes at
// once, and good weather opens only when the night is known.
func TestAJobWaitsForSkyOnlyWhenItsTriggerOpens(t *testing.T) {
	cases := []struct {
		name    string
		trigger int
		want    observatory.StepState
	}{
		{"unsafe weather", 0, observatory.StepDone},
		{"safe weather", 2, observatory.StepRunning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
				w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
					job := jobThatNeedsSetUp()
					job["timeout"] = "24h"
					spec["triggers"].([]any)[c.trigger].(map[string]any)["run"] = []any{job}
				})
				w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
				w.weather("Alert")
				time.Sleep(time.Minute)
				w.weather("Ok")
				time.Sleep(time.Hour)
				synctest.Wait()
				if run := lastRun(t, w, observatory.DomeKind, "lab", triggerName(c.trigger)); run.State != c.want {
					t.Errorf("without sky, the run is %s %+v, want %s", run.State, run.Actions, c.want)
				}
				w.sky.SetDown(false)
				if run := w.runEnds(observatory.DomeKind, "lab", triggerName(c.trigger), 10*time.Minute); run.State != observatory.StepDone {
					t.Errorf("with sky, the run is %s %q, want Done", run.State, run.Summary)
				}
			})
		})
	}
}

// The dome parks after the telescope's run, whose job lays the telescope
// flat. That run closes nothing itself, so only its condition says that a
// close can depend on it.
func TestADomeThatParksAfterAJobClosesWithoutSky(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) {
			spec["triggers"] = []any{map[string]any{
				"when": map[string]any{"kind": "WeatherStation", "name": "lab", "type": "Safe", "status": "False"},
				"run":  []any{jobThatNeedsSetUp()},
			}}
		})
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			park := spec["triggers"].([]any)[0].(map[string]any)["run"].([]any)[0].(map[string]any)
			park["after"] = []any{map[string]any{"kind": "Mount"}, map[string]any{"kind": "Telescope", "name": "east"}}
		})
		w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.weather("Alert")
		if dome := w.runEnds(observatory.DomeKind, "lab", "triggers[0]", time.Minute); dome.State != observatory.StepDone {
			t.Errorf("the dome's run is %s %q, want Done", dome.State, dome.Summary)
		}
		if job := lastRun(t, w, observatory.TelescopeKind, "east", "triggers[0]"); job.State != observatory.StepDone {
			t.Errorf("the telescope's run is %s %q, want Done", job.State, job.Summary)
		}
	})
}
