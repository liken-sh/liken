package main

// Tests of when a SetUp ends that the operator reads from the API: after a
// restart, after an edit, and from a client with a wrong clock. Only the
// night in the Observatory's status survives a restart. While sky is away,
// a SetUp of any other night starts nothing.
//
// The default night of the fake sky runs from noon at 16:38 UTC to dawn at
// 10:27 UTC, and the bubble's clock starts at midnight UTC.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const waitsForSky = "Waiting for Telescope east SetUp=True, which is True, but sky doesn't answer when it expires"

// amendStatus changes the stored status of a resource, as an operator of
// another version could have written it.
func (w *world) amendStatus(kind observatory.Kind, name string, change func(status map[string]any)) {
	w.t.Helper()
	object, ok := w.api.object(kindCollection(kind), name)
	if !ok {
		w.t.Fatalf("%s %s does not exist", kind.Name, name)
	}
	change(object["status"].(map[string]any))
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	w.api.store(kindCollection(kind), name, object, "MODIFIED")
}

// requirement returns the Requires step of a reservation after the operator
// has had time to start it.
func (w *world) requirement(name string) observatory.Step {
	w.t.Helper()
	time.Sleep(10 * time.Minute)
	synctest.Wait()
	r, _ := w.reservation(name)
	return stepOf(r, observatory.StepRequires)
}

func TestARestartWithoutSkyKeepsOnlyTheStoredNight(t *testing.T) {
	midnight := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	forget := func(w *world) {
		w.amendStatus(observatory.ObservatoryKind, "lab", func(status map[string]any) { delete(status, "night") })
		w.amendStatus(observatory.TelescopeKind, "east", func(status map[string]any) {
			status["setUpExpiryTime"] = midnight.Add(34 * time.Hour).Format(time.RFC3339)
		})
	}
	cases := []struct {
		name string
		at   time.Duration
		// change edits the stored status while the operator is stopped.
		change func(*world)
		// starts is whether the reservation starts without sky, and
		// expires is whether the SetUp has expired once sky answers.
		starts, expires bool
	}{
		{"set up tonight", 19 * time.Hour, func(*world) {}, true, false},
		{"set up this morning, before the noon of the stored night", 11 * time.Hour, func(*world) {}, false, false},
		{"set up last night", 5 * time.Hour, func(*world) {}, false, true},
		{"set up tonight, in a status with no night", 19 * time.Hour, forget, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.require(observatory.TelescopeKind, "east", setUpRequired)
				time.Sleep(18 * time.Hour)
				w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
				w.sky.SetDown(true)
				w.halt()
				w.setUpAt(observatory.TelescopeKind, "east", true, midnight.Add(c.at), time.Time{})
				c.change(w)
				time.Sleep(time.Until(midnight.Add(20 * time.Hour)))
				w.start()

				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				step := w.requirement("east-tonight")
				if started := step.State == observatory.StepDone; started != c.starts || (!started && !strings.HasPrefix(step.Summary, waitsForSky)) {
					t.Errorf("without sky, Requires = %s %q, want started %v, or the wait for sky", step.State, step.Summary, c.starts)
				}
				if c := w.isSetUp(observatory.TelescopeKind, "east"); c.Status != observatory.ConditionTrue {
					t.Errorf("without sky, SetUp = %+v, want True", c)
				}
				if got := w.setUpExpiryTime(observatory.TelescopeKind, "east"); got.IsZero() == c.starts {
					t.Errorf("without sky, setUpExpiryTime = %s, want one only for a SetUp of the stored night", got)
				}

				w.sky.SetDown(false)
				step = w.requirement("east-tonight")
				if started := step.State == observatory.StepDone; started == c.expires {
					t.Errorf("with sky, Requires = %s %q, want started %v", step.State, step.Summary, !c.expires)
				}
				if expired := w.isSetUp(observatory.TelescopeKind, "east").Reason == observatory.ReasonExpired; expired != c.expires {
					t.Errorf("with sky, the SetUp expired is %v, want %v", expired, c.expires)
				}
			})
		})
	}
}

// The operator stops during a night and starts after it, with sky away the
// whole time. The stored night says when the SetUp ended.
func TestASetUpOfTheStoredNightExpiresWithoutSky(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
		dawn := labDawn(time.Now())
		w.sky.SetDown(true)
		w.halt()
		time.Sleep(time.Until(dawn) + time.Hour)
		w.start()
		time.Sleep(time.Minute)
		if c := w.isSetUp(observatory.TelescopeKind, "east"); c.Reason != observatory.ReasonExpired || !strings.HasPrefix(c.Message, "Expired at "+dawn.Format(time.RFC3339)) {
			t.Errorf("SetUp = %+v, want Expired at %s", c, dawn.Format(time.RFC3339))
		}
	})
}

// A person sets the telescope up with an --until, and then again without
// one, while sky is away. The time that the operator wrote for the first
// SetUp says nothing about the second.
func TestTheUntilOfAnEarlierSetUpDoesNotCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorldWith(t, func(w *world) { w.sky.SetDown(true) })
		w.require(observatory.TelescopeKind, "east", setUpRequired)
		w.setUp(observatory.TelescopeKind, "east", true, time.Now().Add(35*time.Hour))
		time.Sleep(time.Minute)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		time.Sleep(24 * time.Hour)
		if got := w.setUpExpiryTime(observatory.TelescopeKind, "east"); !got.IsZero() {
			t.Errorf("setUpExpiryTime = %s, want none, because the operator doesn't know the dawn", got)
		}
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		if step := w.requirement("east-tonight"); !strings.HasPrefix(step.Summary, waitsForSky) || w.telescopeTouched() {
			t.Errorf("Requires = %s %q, want the wait for sky", step.State, step.Summary)
		}
	})
}

// The Observatory moves while sky is away. The dawn of its old place says
// nothing about the new one.
func TestTheDawnOfTheOldPlaceDoesNotCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.require(observatory.TelescopeKind, "east", setUpRequired)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
		w.sky.SetDown(true)
		w.amend(observatory.ObservatoryKind, "lab", func(spec map[string]any) {
			spec["location"].(map[string]any)["longitude"] = 100
		})
		w.nightKnown(observatory.ConditionFalse, observatory.ReasonSkyNoAnswer)
		if got := w.setUpExpiryTime(observatory.TelescopeKind, "east"); !got.IsZero() || w.observatoryNow().Status.Night != nil {
			t.Errorf("setUpExpiryTime = %s and status.night = %+v, want neither", got, w.observatoryNow().Status.Night)
		}
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		if step := w.requirement("east-tonight"); !strings.HasPrefix(step.Summary, waitsForSky) || w.telescopeTouched() {
			t.Errorf("Requires = %s %q, want the wait for sky", step.State, step.Summary)
		}
	})
}

// skyFrom1973 makes the fake sky refuse a time before 1973, as sky does.
func (w *world) skyFrom1973() {
	w.sky.OnNight(func(q sky.NightQuestion) (sky.NightAnswer, error) {
		if q.Time.Year() < 1973 {
			return sky.NightAnswer{}, clienttest.Refuse("time: %s is before 1973", q.Time.Format(time.RFC3339))
		}
		return clienttest.Answers(q.Time).Night, nil
	})
}

func TestASetUpFromBeforeTheTimesOfSkyHasExpired(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
	}{
		{"the zero time, which a client leaves", time.Time{}},
		{"a clock that starts at 1970", time.Unix(10, 0).UTC()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorldWith(t, (*world).skyFrom1973)
				w.setUpAt(observatory.TelescopeKind, "east", true, c.at, time.Time{})
				time.Sleep(time.Minute)
				if got := w.isSetUp(observatory.TelescopeKind, "east"); got.Status != observatory.ConditionFalse || got.Reason != observatory.ReasonExpired {
					t.Errorf("SetUp = %+v, want False with the reason Expired", got)
				}
				w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
			})
		})
	}
}

// sky refuses to answer about this night until something changes, such as a
// clock that NTP corrects. The status says that sky refused and why, and
// the operator finds the night later with no other change to wake it.
func TestTheStatusSaysWhySkyRefused(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		healed := time.Now().Add(time.Hour)
		w := startWorldWith(t, func(w *world) {
			w.sky.OnNight(func(q sky.NightQuestion) (sky.NightAnswer, error) {
				if time.Now().Before(healed) {
					return sky.NightAnswer{}, clienttest.Refuse("time: the clock is wrong")
				}
				return clienttest.Answers(q.Time).Night, nil
			})
		})
		w.require(observatory.TelescopeKind, "east", setUpRequired)
		w.setUp(observatory.TelescopeKind, "east", true, time.Time{})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})

		known := w.nightKnown(observatory.ConditionFalse, observatory.ReasonSkyRefused)
		if !strings.Contains(known.Message, "refused") || !strings.HasSuffix(known.Message, "time: the clock is wrong") || strings.Contains(known.Message, "doesn't answer") {
			t.Errorf("the message of NightKnown = %q, want the refusal with its reason", known.Message)
		}
		step := w.requirement("east-tonight")
		if want := "Waiting for Telescope east SetUp=True, which is True, but sky refused to say when it expires: time: the clock is wrong"; !strings.HasPrefix(step.Summary, want) || strings.Contains(step.Summary, "doesn't answer") {
			t.Errorf("Requires = %s %q, want it to start with %q", step.State, step.Summary, want)
		}

		time.Sleep(time.Until(healed) + 2*refusedPause)
		w.nightKnown(observatory.ConditionTrue, observatory.ReasonNightAnswered)
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
	})
}
