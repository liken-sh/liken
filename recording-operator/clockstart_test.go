package main

// What J does when something goes wrong: a start that is refused, late, or somebody
// else's, and a press that comes twice.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// The reason of a refused start stays, and the page doesn't say "starting".
func TestARefusedStartKeepsItsReason(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.refusing = true
	e.key("j")
	e.wait(100 * time.Millisecond)
	if got := e.drawn().Clock; got != nil {
		t.Errorf("a start that was refused is on the page: %+v", got)
	}
	e.wait(6 * time.Second)
	if got := e.message(); got != "That didn't work: refused" {
		t.Errorf("after 6 seconds the page says %q", got)
	}
}

// The same with the real writer: the API server refuses the patch.
func TestARefusedStartInTheRoom(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		r.api.change(func(a *fakeAPI) { a.forbidden[recordersKind] = true })
		r.types("j")
		wait(200 * time.Millisecond)
		first := r.picture(t)
		if first.Page.Clock != nil {
			t.Errorf("the refused start is on the page as %+v, with the message %q", first.Page.Clock, first.Message)
		}
		wait(6 * second)
		if got := r.picture(t).Message; got != first.Message {
			t.Errorf("the message %q became %q", first.Message, got)
		}
	})
}

// The mixer went off with the drums on. The next day the conductor's pod is new and
// refuses the startAt that is still in the spec. Nobody pressed anything.
func TestAStartOfLastNightIsNotNews(t *testing.T) {
	t.Parallel()
	expired := clockLine{State: clockStopped, Run: "2026-12-20T21:00:00.000Z", Reason: "StartExpired", Message: "The start arrived late"}
	for name, before := range map[string]clockLine{
		"the page began with the conductor": {State: "connecting", Message: "It hasn't read the Recorder yet"},
		"the mixer was off for the night":   {State: clockStopped, Run: expired.Run, Reason: "SinkLost", Message: "The Sink is gone"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			e.p, e.deafConductor = &pages{}, true
			e.f.clock.conductor = conductorHearing{}
			e.f.clock.conductor.hear(before, e.f.now)
			e.wait(time.Second)
			e.f.clock.conductor.hear(expired, e.f.now)
			e.wait(time.Second)
			if got := e.message(); got != "" {
				t.Errorf("the page says %q", got)
			}
		})
	}
}

// A key that bounces, or a press that somebody repeats because nothing sounds yet.
func TestJTwiceWithinAMomentIsOnePress(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.key("j")
	e.wait(150 * time.Millisecond)
	e.key("j")
	if wrote := effectsOf[writeClock](e); len(wrote) != 1 {
		t.Errorf("a quick pair of presses wrote %v", wrote)
	}
}

// Somebody starts the clock with kubectl in the same moment.
func TestAStartThatSomebodyElseWon(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.key("j")
	e.deafConductor = true
	e.f.clock.conductor.hear(clockLine{State: clockRunning, Run: "of-somebody-else", Tempo: recording.UsualTempo, Bar: &clockBar{}}, e.f.now)
	e.wait(6 * time.Second)
	if got := e.message(); got != "" {
		t.Errorf("the clock runs, and the page says %q", got)
	}
}

// Without the way to the conductor, a bar can be longer than the patience of J.
func TestAStopInALongBarWithoutTheConductor(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.deafConductor = true
	e.f.clock.conductor = conductorHearing{}
	e.f.clock.status = &recording.ClockStatus{Running: true, StartAt: e.p.clock.run, Tempo: recording.Tempo{BeatsPerMinute: 60, Beats: 6, Unit: 8}}
	e.key("j")
	e.wait(5500 * time.Millisecond)
	if got := e.message(); got != "" {
		t.Errorf("in the last bar, which takes 6 seconds, the page says %q", got)
	}
}

func TestAStopThatNothingObeysIsSaid(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.deafConductor = true
	e.key("j")
	e.wait(9 * time.Second)
	if got := e.message(); got != "The clock didn't stop. Press J to try again" {
		t.Errorf("the page says %q", got)
	}
}

// The program beside the conductor lost it for a moment. The drums go on, so the page
// takes the status, and claims no beat.
// The conductor goes on when neither the operator nor the screen hears it, for example
// while the program beside it starts again.
func TestJStopsAClockThatNobodyHearsAnyMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.addPhone()
			w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
			w.api.put(midiClocksKind, midiClockNamed(clockName))
			w.api.put(recordersKind, practice(clocking))
			w.api.put(sequencersKind, drumsObject(clockName))
		})
		wait(second)
		r.startConductor(t)
		r.followClock(t)
		wait(3 * second)
		r.types("j")
		wait(3 * second)
		r.recorders.conductor.change(func() { r.recorders.conductor.down = true })
		wait(2 * second)
		if held := r.world.recorder(t).Status.Clock; held != nil {
			t.Fatalf("the operator can't hear the conductor, and status.clock is %+v", held)
		}
		if got := clockWords(r.picture(t).Page.Clock); got != "playing" {
			t.Errorf("the conductor goes on, and the page has the clock %q", got)
		}
		r.types("j")
		wait(second)
		if r.clock(t).StartAt != "" {
			t.Errorf("J didn't stop the clock, and the page says %q", r.picture(t).Message)
		}
		// follow-clock can't tell the conductor.
		if got := r.picture(t); clockWords(got.Page.Clock) != "playing" || got.Message != "The clock stops when its program answers again" {
			t.Errorf("after J the page has the clock %q and says %q", clockWords(got.Page.Clock), got.Message)
		}
		wait(goesUnheard)
		if clock := r.picture(t).Page.Clock; clock != nil {
			t.Errorf("long after the last word of the conductor the page has the clock %+v", clock)
		}
		r.types("j")
		wait(second)
		if got := r.picture(t).Message; !strings.HasPrefix(got, "The clock can't start. ") {
			t.Errorf("the next J is a start, and the page says %q", got)
		}
	})
}

// Without the network of the screen, the stop reaches the conductor all the same.
func TestTheLastBarOfAnUnheardClock(t *testing.T) {
	t.Parallel()
	now := time.Now()
	h := conductorHearing{state: clockRunning, run: "ours", tempo: recording.UsualTempo, bar: 5}
	h.lose(now)
	bar := lengthOfBar(recording.UsualTempo)
	for _, c := range []struct {
		since time.Time
		after time.Duration
		want  string
	}{
		{time.Time{}, bar + second, clockRunning},
		{now, bar - 100*time.Millisecond, clockStopping},
		{now, bar + 100*time.Millisecond, clockStopped},
	} {
		if got := h.at(now.Add(c.after)).unwanted(c.since, now.Add(c.after)); got.state != c.want {
			t.Errorf("%s after J at %v, the clock is %q, want %q", c.after, c.since, got.state, c.want)
		}
	}
}

// The program that passes a stop on has no connection to the conductor.
func TestAStopThatNobodyPassesOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		run := r.startsClock(t)
		wait(3 * second)
		r.clockSays(`{"state":"connecting"}`)
		wait(second)
		r.types("j")
		wait(4 * second)
		got := r.picture(t)
		if r.clock(t).StartAt != "" || clockWords(got.Page.Clock) != "playing" || got.Message != "The clock stops when its program answers again" {
			t.Errorf("after J the start is %q, the clock %q, and the page says %q", r.clock(t).StartAt, clockWords(got.Page.Clock), got.Message)
		}
		r.clockSays(clockLineOf("stopping", run, 9))
		r.clockSays(`{"state":"stopped"}`)
		wait(second)
		if clock := r.picture(t).Page.Clock; clock != nil {
			t.Errorf("after the stop the page has the clock %+v", clock)
		}
	})
}

func TestJRightAfterTheConductorWentSilent(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		silent func(h *conductorHearing, now time.Time)
		says   string
	}{
		"the connection ended":              {(*conductorHearing).lose, ""},
		"the program beside it starts anew": {func(h *conductorHearing, now time.Time) { h.hear(clockLine{State: clockConnecting}, now) }, "The clock stops when its program answers again"},
	} {
		t.Run(name, func(t *testing.T) {
			e := jamming(t)
			e.deafConductor = true
			c.silent(&e.f.clock.conductor, e.f.now)
			before := len(effectsOf[writeClock](e))
			e.key("j")
			if wrote := effectsOf[writeClock](e)[before:]; len(wrote) != 1 || wrote[0].Fields["startAt"] != nil {
				t.Errorf("J wrote %v, want a stop", wrote)
			}
			e.wait(10 * time.Second)
			if got := e.message(); got != c.says {
				t.Errorf("nobody knows whether the clock stopped, and the page says %q, want %q", got, c.says)
			}
		})
	}
}

func TestTheClockGoesOnWhileItsConductorConnectsAgain(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.deafConductor = true
	e.f.clock.status = &recording.ClockStatus{Running: true, StartAt: e.p.clock.run, Tempo: recording.UsualTempo}
	e.f.clock.conductor.hear(clockLine{State: "connecting"}, e.f.now)
	e.wait(100 * time.Millisecond)
	if got := clockWords(e.drawn().Clock); got != "playing" {
		t.Errorf("the page has the clock %q", got)
	}
	e.f.clock.conductor.hear(clockLine{State: clockRunning, Run: e.p.clock.run, Tempo: recording.UsualTempo, Bar: &clockBar{Number: 7}}, e.f.now)
	if got := clockWords(e.drawn().Clock); got != "bar 7" {
		t.Errorf("in the middle of a bar the page has %q", got)
	}
}
