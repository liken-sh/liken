package main

// The keys and the rows of a clock on the live view. The evening is the API
// server and the conductor here: it writes what a key asks for, starts the clock
// a third of a second later, and says each bar as it begins.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// drumPatterns has patterns of two styles in 4/4, and one in 3/4.
func drumPatterns() []sequencerPattern {
	return []sequencerPattern{
		{Name: "straight-eighths", Style: "rock", Beats: 4, Unit: 4}, {Name: "half-time", Style: "rock", Beats: 4, Unit: 4},
		{Name: "slow-waltz", Style: "jazz", Beats: 3, Unit: 4}, {Name: "medium-swing", Style: "jazz", Beats: 4, Unit: 4},
	}
}

func readySequencer(name string, channel int, patterns []sequencerPattern) sequencer {
	s := sequencer{Metadata: recording.Metadata{Name: name, Namespace: "music", UID: name + "-uid", Generation: 1}}
	s.Spec.Clock, s.Spec.Plays.Synthesizer, s.Spec.Plays.Channel = "desk", "sound-module", channel
	s.Status.Patterns = patterns
	s.Status.Conditions = []conditions.Condition{{Type: "Ready", Status: conditions.True, Reason: "CablesConnected"}}
	return s
}

// withClock is an evening with a clock, a click, and drums.
func withClock(t *testing.T) *evening {
	e := newEvening(t)
	e.withKeyboard()
	e.f.recorder.Spec.Clock = &recording.Clock{Name: "desk", Playback: "computer"}
	drums := readySequencer("drums", 10, drumPatterns())
	drums.Spec.Pattern = "straight-eighths"
	e.f.clock = clockFacts{
		wanted: e.f.recorder.Spec.Clock, kind: kindThere,
		ready:      conditions.Condition{Type: clockCondition, Status: conditions.True, Reason: "ClockReady"},
		sequencers: []sequencer{readySequencer("click", 10, []sequencerPattern{{Name: "every-beat"}, {Name: "count-in"}}), drums},
		conductor:  conductorHearing{state: clockStopped},
	}
	e.wait(50 * time.Millisecond)
	return e
}

// jamming is that evening in its fifth bar, at 96.
func jamming(t *testing.T) *evening {
	e := withClock(t)
	e.f.clock.wanted.BeatsPerMinute = 96
	e.key("j")
	e.wait(300*time.Millisecond + 5*2500*time.Millisecond + 700*time.Millisecond)
	return e
}

func (e *evening) writesClock(do writeClock) {
	if e.refusing {
		e.p.clockUnwritten(e.f, "That didn't work: refused", do.Fields)
		return
	}
	body, _ := json.Marshal(merged(asObject(e.t, *e.f.clock.wanted), asObject(e.t, do.Fields)))
	var next recording.Clock
	if err := json.Unmarshal(body, &next); err != nil {
		e.t.Fatal(err)
	}
	e.f.recorder.Spec.Clock, e.f.clock.wanted = &next, &next
}

func asObject(t *testing.T, value any) object {
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out object
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *evening) writesSequencer(do writeSequencer) {
	e.f.clock.sequencers = slices.Clone(e.f.clock.sequencers)
	at := slices.IndexFunc(e.f.clock.sequencers, func(s sequencer) bool { return s.Metadata.UID == do.UID })
	body, _ := json.Marshal(do.Fields)
	_ = json.Unmarshal(body, &e.f.clock.sequencers[at].Spec)
}

// clockGoesOn is the conductor.
func (e *evening) clockGoesOn() {
	clock, wanted := &e.f.clock.conductor, e.f.clock.wanted
	if wanted == nil || e.deafConductor {
		return
	}
	wish := wanted.Tempo.Or(recording.UsualTempo)
	bar := time.Duration(float64(wish.Beats) * 60 / wish.BeatsPerMinute * float64(time.Second))
	switch {
	case wanted.StartAt != "" && wanted.StartAt != clock.run:
		clock.hear(clockLine{State: clockStarting, Run: wanted.StartAt, Tempo: wish}, e.f.now)
		e.clockFrom = e.f.now.Add(300 * time.Millisecond)
	case clock.state == clockStarting && !e.f.now.Before(e.clockFrom):
		clock.hear(clockLine{State: clockRunning, Run: clock.run, Tempo: wish, Bar: &clockBar{Number: 0}}, e.f.now)
	case !clock.goes():
	case wanted.StartAt == "" && wanted.StopImmediately:
		clock.hear(clockLine{State: clockStopped, Run: clock.run}, e.f.now)
	case !e.f.now.Before(e.clockFrom.Add(bar)):
		e.clockFrom = e.clockFrom.Add(bar)
		if wanted.StartAt == "" {
			clock.hear(clockLine{State: clockStopped, Run: clock.run}, e.f.now)
			return
		}
		clock.hear(clockLine{State: clockRunning, Run: clock.run, Tempo: wish, Bar: &clockBar{Number: clock.bar + 1}}, e.f.now)
	case wanted.StartAt == "" && clock.state == clockRunning:
		clock.hear(clockLine{State: clockStopping, Run: clock.run, Tempo: wish, Bar: &clockBar{Number: clock.bar}}, e.f.now)
	}
}

func (e *evening) drawn() *picturedPage {
	page, _ := e.p.draw(e.f)
	return page
}

func (e *evening) message() string {
	_, message := e.p.draw(e.f)
	return message
}

func TestJStartsTheClockAndStopsIt(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	if e.drawn().Clock != nil {
		t.Fatalf("a clock that stands is on the page: %+v", e.drawn().Clock)
	}
	e.key("j")
	starts := effectsOf[writeClock](e)
	if len(starts) != 1 {
		t.Fatalf("J wrote %v", starts)
	}
	at, err := time.Parse(time.RFC3339, starts[0].Fields["startAt"].(string))
	if err != nil || at.Sub(e.f.now).Abs() > time.Second || starts[0].Fields["stopImmediately"] != nil {
		t.Errorf("J wrote %v at %s", starts[0].Fields, e.f.now)
	}
	if clock := e.drawn().Clock; clock == nil || clock.Place != "starting" {
		t.Errorf("right after J, the page has the clock %+v", clock)
	}
	var places []string
	for range 7 {
		e.wait(600 * time.Millisecond)
		places = append(places, clockWords(e.drawn().Clock))
	}
	if got, want := strings.Join(places, ", "), "count-in 1, count-in 2, count-in 3, count-in 4, bar 1 1, bar 1 2, bar 1 3"; got != want {
		t.Errorf("the page counted\n%s\nand not\n%s", got, want)
	}
	e.key("j")
	if last := effectsOf[writeClock](e)[1].Fields; last["startAt"] != nil || len(last) != 1 {
		t.Errorf("the second J wrote %v", last)
	}
	e.wait(100 * time.Millisecond)
	if clock := e.drawn().Clock; clock.Place != "last bar" {
		t.Errorf("the last bar has the words %q", clock.Place)
	}
	e.wait(2 * time.Second)
	if clock := e.drawn().Clock; clock != nil {
		t.Errorf("a clock that stopped is on the page: %+v", clock)
	}
}

func clockWords(c *picturedClock) string {
	if c == nil {
		return "nothing"
	}
	if c.Beat == 0 {
		return c.Place
	}
	return c.Place + " " + string(rune('0'+c.Beat))
}

func TestJWaitsForTheClockAndSaysWhenItDoesntStart(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.deafConductor = true
	e.key("j", "j")
	if wrote := effectsOf[writeClock](e); len(wrote) != 1 {
		t.Errorf("two quick presses wrote %v", wrote)
	}
	e.wait(4 * time.Second)
	if e.message() != "" {
		t.Errorf("after 4 seconds the page says %q", e.message())
	}
	e.wait(1100 * time.Millisecond)
	if want := "The clock didn't start in 5 seconds. Press J to try again"; e.message() != want {
		t.Errorf("after 5 seconds the page says %q", e.message())
	}
	e.key("j")
	if wrote := effectsOf[writeClock](e); len(wrote) != 2 || wrote[0].Fields["startAt"] == wrote[1].Fields["startAt"] {
		t.Errorf("the next J wrote %v", wrote)
	}
}

// The bar that plays is slower than the tempo that somebody just chose, and the
// screen hears nothing of the clock but its status.
func TestTheLastBarHasTheTimeOfItsOwnTempo(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.deafConductor = true
	e.f.clock.conductor = conductorHearing{}
	e.f.clock.status = &recording.ClockStatus{Running: true, StartAt: e.p.clock.run, Tempo: recording.Tempo{BeatsPerMinute: 40, Beats: 6, Unit: 8}}
	e.f.clock.wanted.Tempo = recording.Tempo{BeatsPerMinute: 240, Beats: 6, Unit: 8}
	e.key("j")
	e.wait(8 * time.Second)
	if got := e.message(); got != "" {
		t.Errorf("in the last bar, which takes 9 seconds, the page says %q", got)
	}
	e.wait(7 * time.Second)
	if want := "The clock didn't stop. Press J to try again"; e.message() != want {
		t.Errorf("a second after the time for the last bar, the page says %q", e.message())
	}
}

// The operator can't reach the conductor. The conductor still does what the Recorder
// says.
func unreachable(t *testing.T) *evening {
	e := withClock(t)
	e.deafConductor = true
	e.f.clock.ready = conditions.Condition{Type: clockCondition, Status: conditions.False, Reason: reasonConductorUnreachable, Message: "The conductor in the pod practice-conductor-0 doesn't answer the operator: connection refused"}
	return e
}

func TestJWorksWithoutAnAnswerOfTheConductor(t *testing.T) {
	t.Parallel()
	t.Run("the screen hears it", func(t *testing.T) {
		e := unreachable(t)
		e.key("j")
		if wrote := effectsOf[writeClock](e); len(wrote) != 1 || wrote[0].Fields["startAt"] == nil || e.message() != "" {
			t.Errorf("J wrote %v, and the page says %q", wrote, e.message())
		}
	})
	t.Run("nobody hears it", func(t *testing.T) {
		e := unreachable(t)
		e.f.clock.conductor = conductorHearing{}
		e.key("j")
		started := e.message()
		e.wait(6 * time.Second)
		after := e.message()
		foot := fmt.Sprint(e.drawn().Foot)
		e.key("j")
		stopped := e.message()
		e.wait(10 * time.Second)
		wrote := effectsOf[writeClock](e)
		if len(wrote) != 2 || wrote[0].Fields["startAt"] == nil || wrote[1].Fields["startAt"] != nil {
			t.Fatalf("the two J wrote %v", wrote)
		}
		const unseen = "The screen can't see it: the condition ClockReady says why"
		if started != "The clock starts. "+unseen || after != started || stopped != "The clock stops at the end of the bar, if it runs. "+unseen || e.message() != stopped {
			t.Errorf("the page said %q, %q, %q, and %q", started, after, stopped, e.message())
		}
		if !strings.Contains(foot, "stop the clock") {
			t.Errorf("after the start, the foot is %s", foot)
		}
	})
}

// The count-in of the song would come over the drums.
func TestASongStopsAClockThatNobodyHears(t *testing.T) {
	t.Parallel()
	e := unreachable(t)
	e.f.clock.conductor = conductorHearing{}
	e.f.songs = []recording.Song{withChorus("guitar")}
	e.key("j")
	e.wait(6 * time.Second)
	e.key("enter", "enter")
	wrote := effectsOf[writeClock](e)
	if last := wrote[len(wrote)-1]; e.p.song == nil || last.Fields["startAt"] != nil || last.Fields["stopImmediately"] != true {
		t.Errorf("the song is open: %v, and the last write is %v, want a stop at once", e.p.song != nil, last)
	}
}

// The answer to J comes when somebody hears the conductor again.
func TestAnUnheardStartThatExpired(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		run  func(ours string) string
		want string
	}{
		"the one of J":     {func(ours string) string { return ours }, "The clock didn't start: the start arrived too late. Press J to try again"},
		"one of yesterday": {func(string) string { return "2026-12-20T20:00:00Z" }, "The clock starts. " + cantSeeClock},
	} {
		t.Run(name, func(t *testing.T) {
			e := unreachable(t)
			e.f.clock.conductor = conductorHearing{}
			e.p = &pages{}
			e.wait(time.Second)
			e.key("j")
			e.wait(12 * time.Second)
			e.f.clock.conductor.hear(clockLine{State: clockStopped, Run: c.run(e.f.clock.wanted.StartAt), Reason: "StartExpired"}, e.f.now)
			e.wait(time.Second)
			if got := e.message(); got != c.want {
				t.Errorf("the page says %q, want %q", got, c.want)
			}
		})
	}
}

// A clock that nobody hears any more counts as one that runs for a while. It is not the
// answer to a start that follows.
func TestAStartWhileTheLastClockIsUnheard(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.deafConductor = true
	e.f.clock.conductor.lose(e.f.now)
	e.key("j")
	e.wait(4 * time.Second)
	lost := e.f.clock.conductor
	e.f.clock.conductor = conductorHearing{state: clockStopped, run: lost.run, bar: -1}
	e.wait(100 * time.Millisecond)
	e.key("j")
	run := e.f.clock.wanted.StartAt
	if run == "" || run == lost.run {
		t.Fatalf("the second J wrote the start %q", run)
	}
	e.f.clock.conductor = lost
	e.wait(2 * time.Second)
	e.f.clock.conductor.hear(clockLine{State: clockStopped, Run: run, Reason: "StartExpired"}, e.f.now)
	e.wait(100 * time.Millisecond)
	if want := "The clock didn't start: the start arrived too late. Press J to try again"; e.message() != want {
		t.Errorf("the page says %q, want %q", e.message(), want)
	}
}

func TestWhyTheClockDoesntStart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(e *evening)
		writes int
		want   string
	}{
		"the room can't have a clock": {func(e *evening) {
			e.f.clock.ready = conditions.Condition{Type: clockCondition, Status: conditions.False, Reason: "MidiClockNotFound", Message: "There is no MidiClock desk"}
		}, 0, "The clock can't start. There is no MidiClock desk"},
		"a mixer that is off": {func(e *evening) {
			e.f.clock.ready = conditions.Condition{Type: clockCondition, Status: conditions.False, Reason: "PlaybackNotReady", Message: "Nothing gives the clock its speed. The Studio practice-room says: rack has no Sink"}
		}, 0, "The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in"},
		"an operator that knows no clocks": {func(e *evening) { e.f.clock.ready = conditions.Condition{} }, 0,
			"The clock can't start: the Recorder has no ClockReady condition yet. Check that recording-operator runs the same release as this screen"},
		"nothing plays on it": {func(e *evening) { e.f.clock.sequencers = nil }, 1,
			"The clock starts, but nothing plays on it. Create a Sequencer with spec.clock: desk"},
		"a cluster without the kind": {func(e *evening) { e.f.clock.sequencers, e.f.clock.kind = nil, kindMissing }, 1,
			"The clock starts, but nothing plays on it. Install midi-operator, and create a Sequencer"},
		"a phone plays a song": {func(e *evening) { e.f.splits = true }, 1, "The song from the phone sends no beat, so the drums and the click don't follow it"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			c.change(e)
			e.key("j")
			if wrote := effectsOf[writeClock](e); len(wrote) != c.writes || e.message() != c.want {
				t.Errorf("J wrote %v, and the page says %q", wrote, e.message())
			}
		})
	}
}

func TestAClockThatFailsSaysWhy(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		line clockLine
		want string
	}{
		"a refused start": {clockLine{State: clockStopped, Reason: "StartExpired", Message: "The start arrived late"}, "The clock didn't start: the start arrived too late. Press J to try again"},
		"a lost sink":     {clockLine{State: clockStopped, Reason: "SinkLost", Message: "The Sink desk is gone"}, "The clock stopped: the mixer went away. Check that it's on and that its USB cable is in, and press J"},
		"no sink":         {clockLine{State: clockStopped, Reason: "SinkMissing", Message: "The Sink desk gave no clock for 6 seconds"}, "The clock didn't start: the mixer doesn't answer. Check that it's on and that its USB cable is in, and press J"},
		"an ended pod":    {clockLine{State: clockStopped, Reason: "Ending", Message: "The conductor's pod is ending"}, "The clock stopped because its program started again. Press J to start it"},
		"another fault":   {clockLine{State: clockStopped, Reason: "Late", Message: "The machine was busy"}, "The clock stopped. The machine was busy"},
		"an ordinary end": {clockLine{State: clockStopped}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			e.key("j")
			c.line.Run = e.p.clock.run
			e.deafConductor = true
			e.f.clock.conductor.hear(c.line, e.f.now)
			e.wait(100 * time.Millisecond)
			if e.message() != c.want {
				t.Errorf("the page says %q", e.message())
			}
		})
	}
}

func TestAnOldFaultOfTheClockIsNotNews(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.p = &pages{}
	e.f.clock.conductor.hear(clockLine{State: clockStopped, Run: "x", Reason: "SinkLost", Message: "The Sink desk is gone"}, e.f.now)
	e.wait(100 * time.Millisecond)
	if e.message() != "" {
		t.Errorf("a page that just began says %q", e.message())
	}
}

func TestTheTempoIsWrittenOnceAfterTheLastPress(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keys []string
		want map[string]any
	}{
		"slower":                    {[]string{"-", "-"}, map[string]any{"beatsPerMinute": 94.}},
		"ten faster":                {[]string{"shift+="}, map[string]any{"beatsPerMinute": 106.}},
		"never too fast":            {slices.Repeat([]string{"shift+="}, 20), map[string]any{"beatsPerMinute": 240.}},
		"another meter":             {[]string{"r"}, map[string]any{"beats": 3, "unit": 4}},
		"a meter of eighths":        {[]string{"r", "r"}, map[string]any{"beats": 6, "unit": 8, "beatsPerMinute": 192.}},
		"never too fast in eighths": {append([]string{"r", "r"}, slices.Repeat([]string{"shift+="}, 40)...), map[string]any{"beatsPerMinute": 480.}},
	} {
		t.Run(name, func(t *testing.T) {
			e := jamming(t)
			before := len(effectsOf[writeClock](e))
			for _, key := range c.keys {
				e.key(key)
			}
			got := effectsOf[writeClock](e)[before:]
			last := got[len(got)-1]
			if string(encoded(t, last.Fields)) != string(encoded(t, c.want)) {
				t.Errorf("the last write is %v, not %v", last.Fields, c.want)
			}
			if last.Quiet <= 0 {
				t.Error("the write doesn't wait for another press")
			}
		})
	}
}

// R keeps the speed of the music: an eighth lasts as long in every meter. Only
// kubectl can choose 12/8, and tempos like the last two.
func TestAnotherMeterKeepsTheSpeed(t *testing.T) {
	t.Parallel()
	tempo := func(beatsPerMinute float64, beats, unit int) recording.Tempo {
		return recording.Tempo{BeatsPerMinute: beatsPerMinute, Beats: beats, Unit: unit}
	}
	for name, c := range map[string]struct {
		from recording.Tempo
		want string
	}{
		"in quarters":                 {tempo(100, 4, 4), "100 in 3/4, 200 in 6/8, 100 in 2/4, 100 in 4/4"},
		"nobody chose one":            {recording.Tempo{}, "100 in 3/4, 200 in 6/8, 100 in 2/4, 100 in 4/4"},
		"in eighths":                  {tempo(145, 6, 8), "72.5 in 2/4, 72.5 in 4/4, 72.5 in 3/4, 145 in 6/8"},
		"a meter that R doesn't have": {tempo(180, 12, 8), "90 in 4/4, 90 in 3/4, 180 in 6/8, 90 in 2/4"},
		"too slow for quarters":       {tempo(60, 6, 8), "40 in 2/4, 40 in 4/4, 40 in 3/4, 60 in 6/8"},
		"too fast for eighths":        {tempo(300, 3, 4), "480 in 6/8, 300 in 2/4, 300 in 4/4, 300 in 3/4"},
	} {
		t.Run(name, func(t *testing.T) {
			e := jamming(t)
			e.f.clock.wanted.Tempo = c.from
			var got []string
			for range 4 {
				e.key("r")
				now := e.f.clock.tempo()
				got = append(got, tempoWords(now.BeatsPerMinute)+" in "+meterOf(now))
			}
			if strings.Join(got, ", ") != c.want {
				t.Errorf("R went to %s\nand not to   %s", strings.Join(got, ", "), c.want)
			}
		})
	}
}

// Another tempo in between is a new speed, also when it's the same number again.
func TestRKeepsTheSpeedThatSomebodyChoseLast(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.f.clock.wanted.Tempo = recording.Tempo{BeatsPerMinute: 60, Beats: 6, Unit: 8}
	e.key("r", "=", "-", "r", "r", "r")
	if got := e.f.clock.tempo(); got != (recording.Tempo{BeatsPerMinute: 80, Beats: 6, Unit: 8}) {
		t.Errorf("40 in quarters became %+v, want 80 in 6/8", got)
	}
}

// A tempo that the keys can't reach comes from kubectl.
func TestNoKeyMakesTheTempoJump(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]float64{"-": 299, "=": 300, "shift+=": 300} {
		t.Run(key, func(t *testing.T) {
			e := jamming(t)
			e.f.clock.wanted.BeatsPerMinute = 300
			e.key(key)
			if got := e.f.clock.tempo().BeatsPerMinute; got != want {
				t.Errorf("the tempo went from 300 to %v, not to %v", got, want)
			}
		})
	}
}

func encoded(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestTappingTheTempo(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	before := len(effectsOf[writeClock](e))
	e.key("b")
	if wrote := effectsOf[writeClock](e)[before:]; len(wrote) != 0 {
		t.Errorf("one tap wrote %v", wrote)
	}
	for range 3 {
		e.wait(500 * time.Millisecond)
		e.key("b")
	}
	wrote := effectsOf[writeClock](e)[before:]
	last := wrote[len(wrote)-1]
	if last.Fields["beatsPerMinute"] != 120. || last.Quiet < 600*time.Millisecond {
		t.Errorf("the taps wrote %v after %s", last.Fields, last.Quiet)
	}
	e.wait(3 * time.Second)
	e.key("b")
	if next := effectsOf[writeClock](e)[before:]; len(next) != len(wrote) {
		t.Errorf("a tap after a pause wrote %v", next[len(wrote):])
	}
}

func TestTheNextPattern(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		beats   int
		pattern string
		key     string
		want    string
	}{
		"next":                              {4, "straight-eighths", "]", "half-time"},
		"before":                            {4, "half-time", "[", "straight-eighths"},
		"another meter is left out":         {4, "half-time", "]", "medium-swing"},
		"after the last comes the first":    {4, "medium-swing", "]", "straight-eighths"},
		"the next style":                    {4, "straight-eighths", "shift+]", "medium-swing"},
		"the style before":                  {4, "half-time", "shift+[", "medium-swing"},
		"only one fits":                     {3, "straight-eighths", "]", "slow-waltz"},
		"without a choice, the second":      {4, "", "]", "half-time"},
		"without a choice, the last before": {4, "", "[", "medium-swing"},
		"a pattern that isn't there":        {4, "gone", "]", "straight-eighths"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = c.beats, 4
			e.f.clock.sequencers[1].Spec.Pattern = c.pattern
			e.p.sequencer = "drums"
			e.key(c.key)
			wrote := effectsOf[writeSequencer](e)
			if len(wrote) != 1 || wrote[0].Name != "drums" || wrote[0].Fields["pattern"] != c.want {
				t.Errorf("the key wrote %+v, not %s", wrote, c.want)
			}
		})
	}
}

// Among programs without styles, the brackets change the first one that has another
// pattern, until somebody selects one.
func TestTheBracketsNeedNoSelection(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	drums := &e.f.clock.sequencers[1]
	for index := range drums.Status.Patterns {
		drums.Status.Patterns[index].Style = ""
	}
	e.key("]")
	if wrote := effectsOf[writeSequencer](e); len(wrote) != 1 || wrote[0].Name != "click" {
		t.Errorf("without a selection the key wrote %+v", wrote)
	}
	e = withClock(t)
	e.f.clock.sequencers[0].Status.Patterns = nil
	e.key("]")
	if wrote := effectsOf[writeSequencer](e); len(wrote) != 1 || wrote[0].Name != "drums" {
		t.Errorf("without a pattern of the click the key wrote %+v", wrote)
	}
}

func TestMutingASequencer(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	// An input can have the same name.
	e.f.inputs[0].name = "drums"
	e.key("6", "down", "down", "down", "down", "m", "down", "m")
	var got []string
	for _, each := range effectsOf[writeSequencer](e) {
		got = append(got, each.Name+" "+string(encoded(t, each.Fields)))
	}
	if want := `drums {"muted":true}, click {"muted":true}, drums {"muted":false}`; strings.Join(got, ", ") != want {
		t.Errorf("the keys wrote %s, not %s", strings.Join(got, ", "), want)
	}
	if mutes := effectsOf[muteInputs](e); len(mutes) != 0 {
		t.Errorf("the keys muted the inputs %v", mutes)
	}
}

func TestTheRowsOfTheSequencers(t *testing.T) {
	t.Parallel()
	failing := func(reason, message string) func(*sequencer) {
		return func(s *sequencer) {
			s.Status.Conditions = []conditions.Condition{{Type: "Ready", Status: conditions.False, Reason: reason, Message: message}}
		}
	}
	for name, c := range map[string]struct {
		change func(*sequencer)
		print  string
		note   string
		dim    bool
	}{
		"plays":               {func(*sequencer) {}, "rock · straight eighths", "", false},
		"nobody chose one":    {func(s *sequencer) { s.Spec.Pattern = "" }, "", "", false},
		"nor does it play":    {func(s *sequencer) { s.Spec.Pattern, s.Status.Conditions = "", nil }, "", "starting", true},
		"a style of words":    {func(s *sequencer) { s.Status.Patterns[0].Style = "bossa-nova" }, "bossa nova · straight eighths", "", false},
		"without a style":     {func(s *sequencer) { s.Status.Patterns[0].Style = "" }, "straight eighths", "", false},
		"starts":              {failing("Starting", "The pod starts"), "rock · straight eighths", "starting", true},
		"nobody saw it yet":   {func(s *sequencer) { s.Status.Conditions = nil }, "rock · straight eighths", "starting", true},
		"another meter":       {failing("MeterNotPlayed", "It plays 4/4 only"), "rock · straight eighths", "doesn't play in 3/4: press ] for another", false},
		"no port":             {failing("NoMatch", "The selector matches no port"), "rock · straight eighths", "a MIDI port is missing: connect the instrument, or correct the Sequencer", false},
		"several ports":       {failing("SeveralMatches", "The selector matches 2 ports"), "rock · straight eighths", "several MIDI ports match: correct the Sequencer", false},
		"another machine":     {failing("DifferentMachines", "They are on two machines"), "rock · straight eighths", "its instruments and the clock aren't on one machine", false},
		"no instrument":       {failing("SynthesizerNotFound", "There is no Synthesizer sound-module"), "rock · straight eighths", "no synthesizer has the name sound-module: correct it in the Sequencer", false},
		"no such part":        {failing("ChannelNotReceived", "No part receives channel 10"), "rock · straight eighths", "sound-module has no sound on MIDI channel 10: select one that does", false},
		"a reason of its own": {failing("Mystery", "The disk is full. Make room on it"), "rock · straight eighths", "The disk is full", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 3, 4
			c.change(&e.f.clock.sequencers[1])
			rows := e.drawn().Rows
			got := rows[len(rows)-1]
			if got.Kind != rowSequencer || got.Name != "drums" || got.Cap != "6" || strings.Join(got.Print, "") != c.print || got.Note != c.note || got.Dim != c.dim {
				t.Errorf("the row is %+v", got)
			}
		})
	}
}

func TestAPartOfASongKeepsItsLetterWhileTheClockStands(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.f.parts = map[uint16]string{keyCodes["b"]: "bass", keyCodes["v"]: "vocals", keyCodes["j"]: "jangle"}
	e.key("b", "v")
	if flips := effectsOf[flipPart](e); len(flips) != 2 {
		t.Errorf("B and V asked for %v", flips)
	}
	e.key("j")
	e.wait(3 * time.Second)
	if flips := effectsOf[flipPart](e); len(flips) != 2 {
		t.Errorf("J asked for %v", flips)
	}
	if !e.f.clock.conductor.goes() {
		t.Fatal("J didn't start the clock")
	}
	e.key("b", "v")
	if flips := effectsOf[flipPart](e); len(flips) != 2 {
		t.Errorf("while the clock runs, B and V asked for %v", flips[2:])
	}
	if keys := e.p.keys(e.f); slices.Contains(keys, keyCodes["v"]) {
		t.Error("the kernel sends V while the clock runs")
	}
}

func TestOpeningASongStopsTheClockAtOnce(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.key("enter", "enter")
	wrote := effectsOf[writeClock](e)
	last := wrote[len(wrote)-1].Fields
	if at, has := last["startAt"]; !has || at != nil || last["stopImmediately"] != true {
		t.Errorf("opening a song wrote %v", last)
	}
	e.wait(100 * time.Millisecond)
	if e.f.clock.conductor.goes() {
		t.Error("the clock still runs in the song")
	}
}

func TestAForgottenClockStops(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during func(e *evening)
		stops  bool
	}{
		"nobody is there":           {func(*evening) {}, true},
		"somebody presses a key":    {func(e *evening) { e.key("/", "/") }, false},
		"somebody plays the guitar": {func(e *evening) { e.f.clock.sounds = true; e.wait(time.Second); e.f.clock.sounds = false }, false},
		"somebody plays a keyboard": {func(e *evening) { e.f.clock.playedAt = e.f.now }, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := jamming(t)
			before := len(effectsOf[writeClock](e))
			e.wait(20 * time.Minute)
			c.during(e)
			e.wait(11 * time.Minute)
			if stopped := len(effectsOf[writeClock](e)) > before; stopped != c.stops {
				t.Errorf("the clock was stopped: %v", stopped)
			}
			if ends := effectsOf[stopRecording](e); len(ends) != 0 {
				t.Errorf("a Recording was ended: %v", ends)
			}
		})
	}
}

func TestWithoutAClockTheMainPageIsTheOneOfBefore(t *testing.T) {
	t.Parallel()
	e, before := withClock(t), newEvening(t)
	e.f.recorder.Spec.Clock, e.f.clock = nil, clockFacts{}
	if got, want := encoded(t, e.drawn()), encoded(t, before.drawn()); string(got) != string(want) {
		t.Errorf("the page is\n%s\nand was\n%s", got, want)
	}
	if got, want := e.p.keys(e.f), before.p.keys(before.f); !slices.Equal(got, want) {
		t.Errorf("the keys are %v and were %v", got, want)
	}
}

func TestARecorderWithoutLayersHasTheClockToo(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.f.recorder.Spec.Layers, e.f.inputs = nil, nil
	e.key("2", "j")
	e.wait(time.Second)
	page := e.drawn()
	if len(page.Rows) != 2 || !page.Rows[1].Muted || page.Clock == nil {
		t.Errorf("the page is %s", encoded(t, page))
	}
}

func TestTheFirstTapAsksForAnother(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	says := func() string {
		page, _ := e.p.draw(e.f)
		return page.Foot[slices.IndexFunc(page.Foot, func(h picturedHint) bool { return h.Keys == "b" })].Does
	}
	e.key("b")
	if got := says(); got != "tap again" {
		t.Errorf("after one tap the foot says %q", got)
	}
	left, waits := e.p.clock.due(e.f.now)
	e.wait(left + 50*time.Millisecond)
	if got := says(); !waits || got != "tap" {
		t.Errorf("after %s without another tap the foot says %q", left, got)
	}
}

func TestTheKeysChangeTheDrumsAndNotTheClickUnlessSomebodySelectsIt(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.key("]")
	e.p.sequencer = "click"
	e.key("]")
	if got := e.changes(); got != "drums half-time, click count-in" {
		t.Errorf("the keys wrote %q", got)
	}
}

// The line with a hit of a pad comes late, and each one by another time.
func TestTheTempoOfTheClockHasTheTimesOfTheHits(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	first := e.f.now
	for beat, late := range []int{5, 60, 2, 33} {
		hit := first.Add(time.Duration(beat) * 500 * time.Millisecond)
		e.f.now = hit.Add(time.Duration(late) * time.Millisecond)
		k := keyNamed("b")
		k.page, k.pad, k.at = e.p.id(), true, hit
		e.carry(e.p.press(e.f, k))
	}
	last, _ := e.did[len(e.did)-1].(writeClock)
	if got := last.Fields["beatsPerMinute"]; fmt.Sprint(got) != "120" {
		t.Errorf("the tempo is %v, want 120", got)
	}
}
