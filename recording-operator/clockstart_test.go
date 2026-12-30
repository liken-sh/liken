package main

// What J does when something goes wrong: a start that is refused, late, or somebody
// else's, and a press that comes twice.

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// The reason of a refused start stays, and the page doesn't say "starting".
func TestARefusedStartKeepsItsReason(t *testing.T) {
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
func TestTheClockGoesOnWhileItsConductorConnectsAgain(t *testing.T) {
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
