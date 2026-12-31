package main

// The chord loop on the live view, with the real control.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// chordKeys are chords in the middle of a keyboard.
var chordKeys = map[string][]int{"Am": {57, 60, 64}, "F": {53, 57, 60}, "C": {48, 52, 55}, "G": {55, 59, 62}}

// holds has the listener say that somebody plays the keys of a chord now, or lets go with
// an empty name.
func (r *room) holds(name string) {
	now := time.Since(sessionStart).Milliseconds() + 100000
	var notes []string
	for _, key := range chordKeys[name] {
		notes = append(notes, fmt.Sprintf("[%d,80,%d,null]", key, now))
	}
	r.recorders.change(func() { r.recorders.notes = keysLine(int(now), strings.Join(notes, ",")) })
	synctest.Wait()
}

// newLoopRoom is a room with a clock and a keyboard that the screen hears.
func newLoopRoom(t *testing.T) *room {
	r := newClockRoom(t, func(w *world) {
		w.addSynth()
		w.recorders.notes = quietKeys
		w.api.edit(recordersKind, practiceKey, func(r object) {
			spec := r["spec"].(object)
			spec["live"], spec["chords"] = object{"notes": true}, object{"inputs": []any{"synth"}}
		})
	})
	r.startListenerPod(t)
	wait(second)
	return r
}

func TestSomebodyTeachesALoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLoopRoom(t)
		r.types("l")
		wait(100 * time.Millisecond)
		run := r.clock(t).StartAt
		if run == "" {
			t.Fatal("L didn't start the clock")
		}
		if learn := r.clock(t).Loop; learn == nil || learn.Learn == nil || learn.Learn.StartAt != run || learn.Learn.Bar != 1 || learn.Learn.Length != 4 {
			t.Fatalf("L wrote the loop %+v, want 4 bars to learn from bar 1 of %s", learn, run)
		}
		r.clockSays(clockLineOf("running", run, 0))
		wait(2 * second)
		for bar, names := range [][2]string{{"Am", "Am"}, {"F", "F"}, {"C", "G"}, {"G", "G"}} {
			r.clockSays(clockLineOf("running", run, bar+1))
			for _, name := range names {
				r.holds(name)
				wait(900 * time.Millisecond)
				r.holds("")
				wait(100 * time.Millisecond)
			}
		}
		r.clockSays(clockLineOf("running", run, 5))
		wait(200 * time.Millisecond)
		got := r.clock(t).Loop
		if got == nil || got.Learn != nil || strings.Join(got.Bars, "|") != "Am|F|C G|G" || got.Begins == nil || got.Begins.StartAt != run || got.Begins.Bar != 1 {
			t.Fatalf("the loop is %+v, want Am, F, C G, and G from bar 1", got)
		}
		if created, _ := r.recordings(); created != 0 {
			t.Errorf("%d sessions started", created)
		}
	})
}

func TestSomebodyTypesALoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLoopRoom(t)
		r.types("right", "a", "m", "right", "f", "right", "c", ",", "g", "enter")
		wait(100 * time.Millisecond)
		if got := r.clock(t); got.Loop == nil || strings.Join(got.Loop.Bars, "|") != "Am|F|C G" || got.StartAt != "" {
			t.Errorf("the clock has %+v with the loop %+v, want Am, F, and C G, and no start", got, got.Loop)
		}
	})
}

// withKeyboard connects a MIDI keyboard that plays an instrument of spec.chords.inputs. holds and
// letsGo play it.
func (e *evening) withKeyboard() {
	e.f.played = func() []playedKey {
		keys := slices.Clone(e.struck)
		for index := range keys {
			if keys[index].down {
				keys[index].end = e.f.now
			}
		}
		return keys
	}
	e.f.chords = heardChords{{input: "synth", keys: e.f.played}}
}

// withoutKeyboard takes it away, and returns what connects it again.
func (e *evening) withoutKeyboard() (connect func()) {
	played, chords := e.f.played, e.f.chords
	e.f.played, e.f.chords = nil, heardChords{{input: "synth"}}
	return func() { e.f.played, e.f.chords = played, chords }
}

func (e *evening) holds(keys ...int) {
	e.letsGo()
	for _, key := range keys {
		e.struck = append(e.struck, playedKey{key: key, start: e.f.now, down: true})
	}
}

func (e *evening) letsGo() {
	for index := range e.struck {
		if e.struck[index].down {
			e.struck[index].end, e.struck[index].down = e.f.now, false
		}
	}
}

// playsHalves plays a chord in each half of a bar of 4 beats at 120, which is a second. An empty name is a rest.
func (e *evening) playsHalves(names ...string) {
	for _, name := range names {
		e.holds(chordKeys[name]...)
		e.wait(800 * time.Millisecond)
		e.letsGo()
		e.wait(200 * time.Millisecond)
	}
}

// loopOf says in one line what the Recorder has: the bars, the bar with which they begin, and
// what somebody teaches.
func loopOf(e *evening) string {
	l := e.f.clock.loopNow()
	text := strings.Join(l.Bars, "|")
	if l.Begins != nil {
		text += fmt.Sprintf(" from %d", l.Begins.Bar)
		if l.Begins.StartAt != e.f.clock.conductor.run {
			text += " of another start"
		}
	}
	if l.Learn != nil {
		text += fmt.Sprintf(" learning %d from %d: %s", l.Learn.Length, l.Learn.Bar, strings.Join(l.Learn.Heard, "|"))
	}
	if l.Off {
		text += " off"
	}
	return strings.TrimSpace(text)
}

// at120 is an evening at the beginning of bar 3 of a clock with 120 beats per minute, so each half bar
// is a second. bars is the loop that is there already.
func at120(t *testing.T, bars ...string) *evening {
	e := withClock(t)
	e.f.clock.wanted.BeatsPerMinute = 120
	if len(bars) > 0 {
		e.f.clock.wanted.Loop = &recording.Loop{Bars: bars}
	}
	e.key("j")
	e.wait(300 * time.Millisecond)
	for e.f.clock.conductor.bar < 3 {
		e.wait(50 * time.Millisecond)
	}
	return e
}

func TestWhatALoopIsAfterSomebodyTaughtIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before []string
		plays  []string
		want   string
	}{
		"a chord for each bar":        {nil, []string{"Am", "Am", "F", "F", "C", "C", "G", "G"}, "Am|F|C|G from 4"},
		"two chords in a bar":         {nil, []string{"Am", "F", "F", "F", "C", "C", "C", "G"}, "Am F|F|C|C G from 4"},
		"a chord that rings":          {nil, []string{"Am", "", "F", "", "", "", "", "G"}, "Am|F||F G from 4"},
		"a chord after a rest":        {nil, []string{"", "", "", "Am", "", "Am", "F", "F"}, "|Am|Am|F from 4"},
		"as long as the last loop":    {[]string{"C", "G"}, []string{"Am", "Am", "F", "F"}, "Am|F from 4"},
		"nobody plays":                {[]string{"C", "G"}, []string{"", "", "", ""}, "C|G"},
		"nobody plays without a loop": {nil, []string{"", "", "", "", "", "", "", ""}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, c.before...)
			e.wait(500 * time.Millisecond)
			e.key("l")
			e.wait(1500 * time.Millisecond)
			e.playsHalves(c.plays...)
			e.wait(100 * time.Millisecond)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

func TestLWithoutAChord(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before []string
		want   string
	}{
		"a first loop":  {nil, "No chord was heard in 4 bars. Press L to try again"},
		"an older loop": {[]string{"C"}, "No chord was heard in 1 bar. The old loop stays"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, c.before...)
			e.key("l")
			e.wait(time.Duration(2*max(4*(1-len(c.before)), 1)+2)*time.Second + 100*time.Millisecond)
			if got := e.message(); got != c.want {
				t.Errorf("the page says %q, want %q", got, c.want)
			}
		})
	}
}

// People play into the beat. A chord that comes a sixteenth early is for the bar that follows.
func TestAChordThatComesEarly(t *testing.T) {
	t.Parallel()
	e := at120(t)
	e.key("l")
	e.wait(1850 * time.Millisecond)
	for _, name := range []string{"Am", "F", "C", "G"} {
		e.holds(chordKeys[name]...)
		e.wait(2 * time.Second)
	}
	e.wait(300 * time.Millisecond)
	if got, want := loopOf(e), "Am|F|C|G from 4"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

// The length can change while somebody plays, and L ends the loop.
func TestTheLengthOfATaughtLoop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		// keys come in the second bar of the loop, at a time in it.
		at   time.Duration
		keys []string
		want string
	}{
		"L in the middle of a bar":        {time.Second, []string{"l"}, "Am|F from 4"},
		"L on the first beat of the next": {100 * time.Millisecond, []string{"l"}, "Am from 4"},
		"shorter":                         {time.Second, []string{"left"}, "Am|F|C from 4"},
		"not shorter than what is played": {time.Second, []string{"left", "left", "left", "left"}, "Am|F from 4"},
		"longer":                          {time.Second, []string{"right"}, "learning 5 from 4: Am|F|C|G"},
		"no L any more":                   {time.Second, []string{"esc"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t)
			e.key("l")
			e.wait(2 * time.Second)
			e.playsHalves("Am", "Am")
			e.holds(chordKeys["F"]...)
			e.wait(c.at)
			e.key(c.keys...)
			e.wait(2*time.Second - c.at)
			e.playsHalves("C", "C", "G", "G")
			e.wait(100 * time.Millisecond)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

func TestLWhileTheClockStands(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.f.clock.wanted.BeatsPerMinute = 120
	e.key("l")
	if e.f.clock.wanted.StartAt == "" || e.f.clock.loopNow().Learn == nil || e.f.clock.loopNow().Learn.Bar != 1 {
		t.Fatalf("after L, the clock is %+v with the loop %q", e.f.clock.wanted, loopOf(e))
	}
	e.wait(2300 * time.Millisecond)
	e.playsHalves("Am", "Am", "F", "F", "C", "C", "G", "G")
	e.wait(100 * time.Millisecond)
	if got, want := loopOf(e), "Am|F|C|G from 1"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

func TestLThatCantBegin(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(e *evening)
		want   string
	}{
		"nothing is heard": {func(e *evening) { e.withoutKeyboard() }, "Nobody hears synth now. The condition ChordsReady says why. Press → to type your chords"},
		"no inputs":        {func(e *evening) { e.f.chords = nil }, "The Recorder has no inputs for chords, so nobody hears yours. Press → to type them, or set spec.chords.inputs"},
		"no mixer": {func(e *evening) {
			e.f.clock.ready = conditions.Condition{Type: clockCondition, Status: conditions.False, Reason: reasonPlaybackNotReady, Message: "no Sink"}
		}, "The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withClock(t)
			c.change(e)
			e.key("l")
			if wrote := effectsOf[writeClock](e); len(wrote) != 0 || e.message() != c.want {
				t.Errorf("L wrote %v, and the page says %q, want %q", wrote, e.message(), c.want)
			}
		})
	}
}

// A clock that stops leaves the loop of before, unless the last bar was heard.
func TestTheClockStopsWhileSomebodyTeaches(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bars       int
		want, says string
	}{
		"in the first bar": {1, "C|G", "The clock stopped before the loop was complete. The old loop stays"},
		"in the last bar":  {2, "Am|F from 4", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "C", "G")
			e.key("l")
			e.wait(2 * time.Second)
			for _, name := range []string{"Am", "F"}[:c.bars] {
				e.playsHalves(name)
				e.wait(500 * time.Millisecond)
				if name == "F" || c.bars == 1 {
					e.key("j")
				}
				e.wait(500 * time.Millisecond)
			}
			e.wait(200 * time.Millisecond)
			if got := loopOf(e); got != c.want || e.message() != c.says {
				t.Errorf("the loop is %q and the page says %q, want %q and %q", got, e.message(), c.want, c.says)
			}
		})
	}
}

// Somebody presses L at the end of the last bar, and the loop ended by itself just before.
func TestALateLDoesntBeginAnotherLoop(t *testing.T) {
	t.Parallel()
	e := at120(t, "C")
	e.key("l")
	e.wait(2 * time.Second)
	e.playsHalves("Am", "Am")
	e.wait(150 * time.Millisecond)
	e.key("l")
	if got, want := loopOf(e), "Am from 4"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

// Somebody who plays without the loop goes on without it, until a new one is there.
func TestALoopThatWasOffStaysOff(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		do   func(e *evening)
		want string
	}{
		"esc":                  {func(e *evening) { e.wait(time.Second); e.key("esc") }, "C|G off"},
		"L again":              {func(e *evening) { e.wait(time.Second); e.key("l") }, "C|G off"},
		"nobody plays":         {func(e *evening) { e.wait(7 * time.Second) }, "C|G off"},
		"a clock that stopped": {func(e *evening) { e.wait(2500 * time.Millisecond); e.key("j"); e.wait(3 * time.Second) }, "C|G off"},
		"a new loop": {func(e *evening) {
			e.wait(2 * time.Second)
			e.playsHalves("Am", "Am", "F", "F")
			e.wait(100 * time.Millisecond)
		}, "Am|F from 4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "C", "G")
			e.key("shift+l", "l")
			c.do(e)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

// One note after the other is a melody, however low it is.
func TestAMelodyTeachesNoChord(t *testing.T) {
	t.Parallel()
	for name, overlap := range map[string]time.Duration{"apart": 0, "legato": 50 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "C")
			e.key("l")
			e.wait(2 * time.Second)
			for _, key := range []int{45, 48, 52, 50, 45, 48, 52, 50} {
				e.struck = append(e.struck, playedKey{key: key, start: e.f.now, down: true})
				e.wait(overlap)
				for index := range e.struck[:len(e.struck)-1] {
					if e.struck[index].down {
						e.struck[index].end, e.struck[index].down = e.f.now, false
					}
				}
				e.wait(250*time.Millisecond - overlap)
			}
			e.letsGo()
			e.wait(100 * time.Millisecond)
			if got := loopOf(e); got != "C" {
				t.Errorf("the loop is %q, want the old one", got)
			}
		})
	}
}

// Another program can run beside the page, and after a restart nobody has heard the clock yet.
func TestLWhileThePageKnowsLittleOfTheClock(t *testing.T) {
	t.Parallel()
	t.Run("nobody knows what it does", func(t *testing.T) {
		t.Parallel()
		e := at120(t, "C", "G")
		before := *e.f.clock.wanted
		e.deafConductor, e.f.clock.conductor = true, conductorHearing{}
		e.key("l")
		if now := *e.f.clock.wanted; now.StartAt != before.StartAt || now.Loop.Learn != nil {
			t.Errorf("L made the clock %+v with the loop %q", now, loopOf(e))
		}
		if got, want := e.message(), "The screen doesn't know yet whether the clock runs. Try again in a moment"; got != want {
			t.Errorf("the page says %q, want %q", got, want)
		}
	})
	t.Run("the Recorder has another start than the one that runs", func(t *testing.T) {
		t.Parallel()
		e := at120(t, "C", "G")
		other := *e.f.clock.wanted
		other.StartAt = "2026-12-21T20:59:00.000Z"
		e.f.recorder.Spec.Clock, e.f.clock.wanted = &other, &other
		e.deafConductor = true // The bars come by hand.
		e.key("l")
		clock := &e.f.clock.conductor
		for bar, name := range []string{"Am", "F", "C"} {
			clock.hear(clockLine{State: clockRunning, Run: clock.run, Tempo: clock.tempo, Bar: &clockBar{Number: 4 + bar}}, e.f.now)
			e.playsHalves(name, name)
		}
		if got, want := loopOf(e), "Am|F from 4"; got != want {
			t.Errorf("the loop is %q, want %q", got, want)
		}
	})
}

func TestAKeyboardThatIsGoneWhileSomebodyTeaches(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before     []string
		gone       time.Duration
		want, says string
	}{
		"for good":                 {[]string{"C", "G"}, 5 * time.Second, "C|G", "Nobody hears synth any more. The old loop stays"},
		"for good, without a loop": {nil, 5 * time.Second, "", "Nobody hears synth any more. Press L to try again"},
		"for a moment":             {[]string{"C", "G"}, 500 * time.Millisecond, "Am|F from 4", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, c.before...)
			e.key("l")
			e.wait(2 * time.Second)
			e.playsHalves("Am")
			connect := e.withoutKeyboard()
			e.wait(c.gone)
			connect()
			e.wait(max(0, time.Second-c.gone))
			if c.gone < time.Second {
				e.playsHalves("F", "F")
				e.wait(100 * time.Millisecond)
			}
			if got := loopOf(e); got != c.want || e.message() != c.says {
				t.Errorf("the loop is %q and the page says %q, want %q and %q", got, e.message(), c.want, c.says)
			}
		})
	}
}

// The end of the loop would be missing, and nobody would know.
func TestAKeyboardThatIsGoneInTheLastBar(t *testing.T) {
	t.Parallel()
	e := at120(t, "C", "G")
	e.key("l")
	e.wait(2 * time.Second)
	e.playsHalves("Am", "Am", "F")
	e.withoutKeyboard()
	e.wait(3 * time.Second)
	if got, want := loopOf(e), "C|G"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
	if got, want := e.message(), "Nobody hears synth any more. The old loop stays"; got != want {
		t.Errorf("the page says %q, want %q", got, want)
	}
}

func TestAKeyboardThatIsAwayBetweenTwoBars(t *testing.T) {
	t.Parallel()
	e := at120(t, "C", "G")
	e.key("l")
	e.wait(2 * time.Second)
	e.playsHalves("Am")
	e.holds(chordKeys["C"]...)
	e.wait(950 * time.Millisecond)
	connect := e.withoutKeyboard()
	e.wait(100 * time.Millisecond)
	connect()
	e.letsGo()
	e.holds(chordKeys["F"]...)
	e.wait(950 * time.Millisecond)
	e.playsHalves("F")
	e.wait(100 * time.Millisecond)
	if got, want := loopOf(e), "Am C|F from 4"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

// The connection to the listener breaks for a moment at the last bar line, and the notes are still
// there after that.
func TestAKeyboardThatIsAwayForAMoment(t *testing.T) {
	t.Parallel()
	for _, away := range []time.Duration{50 * time.Millisecond, 500 * time.Millisecond, 1500 * time.Millisecond} {
		for name, stops := range map[string]bool{"the clock goes on": false, "the clock stops": true} {
			t.Run(name+" "+away.String(), func(t *testing.T) {
				t.Parallel()
				e := at120(t, "C", "G")
				e.key("l")
				e.wait(2 * time.Second)
				e.playsHalves("Am", "Am", "F")
				e.holds(chordKeys["F"]...)
				e.wait(500 * time.Millisecond)
				if stops {
					e.key("j")
				}
				e.wait(450 * time.Millisecond)
				connect := e.withoutKeyboard()
				e.wait(away)
				connect()
				e.wait(100 * time.Millisecond)
				if got := loopOf(e); got != "Am|F from 4" {
					t.Errorf("the loop is %q, and the page says %q", got, e.message())
				}
			})
		}
	}
}

// The bars that are over are in the Recorder, so a control that begins again has them.
func TestControlBeginsAgainWhileSomebodyTeaches(t *testing.T) {
	t.Parallel()
	e := at120(t)
	e.key("l")
	e.wait(2 * time.Second)
	e.playsHalves("Am", "Am", "F", "F")
	e.holds(chordKeys["C"]...)
	e.wait(500 * time.Millisecond)
	e.p = &pages{}
	e.struck = nil
	e.holds(chordKeys["C"]...)
	e.wait(1500 * time.Millisecond)
	e.playsHalves("G", "G")
	e.wait(100 * time.Millisecond)
	if got, want := loopOf(e), "Am|F|C|G from 4"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

// The API server refused some bars, and control started again before it took them. The
// Recorder is the only other place that has them.
func TestControlBeginsAgainWhileTheRecorderMissesBars(t *testing.T) {
	t.Parallel()
	const lost = "A part of the loop got lost. Press ← to type it"
	for name, c := range map[string]struct {
		saved []string
		// after is when control is there again. The last bar ends after 10 seconds.
		after      time.Duration
		want, says string
	}{
		"after the end, without the last bar": {[]string{"Am", "F", "C"}, 10100 * time.Millisecond, "Am|F|C| from 4", lost},
		"after the end, with all bars":        {[]string{"Am", "F", "C", "G"}, 10100 * time.Millisecond, "Am|F|C|G from 4", ""},
		"after the end, without any":          {nil, 10100 * time.Millisecond, "", "No chord was heard in 4 bars. Press L to try again"},
		"in the last bar, without the third":  {[]string{"Am", "F"}, 8100 * time.Millisecond, "Am|F|| from 4", lost},
		"in the last bar, with the third":     {[]string{"Am", "F", "C"}, 8100 * time.Millisecond, "Am|F|C| from 4", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t)
			e.key("l")
			e.wait(time.Second)
			learn := *e.f.clock.wanted.Loop.Learn
			e.wait(c.after - time.Second)
			learn.Heard = c.saved
			e.f.clock.wanted.Loop, e.p = &recording.Loop{Learn: &learn}, &pages{}
			e.wait(10200*time.Millisecond - c.after)
			if got := loopOf(e); got != c.want || e.message() != c.says {
				t.Errorf("the loop is %q and the page says %q, want %q and %q", got, e.message(), c.want, c.says)
			}
		})
	}
}

// What the message says to do.
func TestTheLastBarThatGotLostIsTyped(t *testing.T) {
	t.Parallel()
	e := withLoop(t, "Am", "F", "C", "")
	e.key("left", "g", "enter")
	if got, want := loopOf(e), "Am|F|C|G"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

func TestShiftLTurnsTheLoopOffAndOn(t *testing.T) {
	t.Parallel()
	e := at120(t, "C", "G")
	e.key("shift+l")
	off, drawn := loopOf(e), e.drawn().Loop
	e.key("shift+l")
	if on := loopOf(e); off != "C|G off" || on != "C|G" || !drawn.Off || drawn.Now != nil {
		t.Errorf("shift L made the loop %q and then %q, and the page had %+v", off, on, drawn)
	}
}

// Nothing here touches a session.
func TestTeachingLeavesTheSessionAlone(t *testing.T) {
	t.Parallel()
	e := at120(t)
	e.key("l")
	e.wait(3 * time.Second)
	e.key("right", "left", "l", "right", "a", "enter", "shift+l")
	for _, each := range e.did {
		if _, is := each.(writeClock); !is {
			t.Errorf("a key of the loop did %T", each)
		}
	}
}

func TestTheChordThatSomebodyPlayed(t *testing.T) {
	t.Parallel()
	begin := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	held := func(key, from, to int) playedKey {
		return playedKey{key: key, start: begin.Add(time.Duration(from) * time.Millisecond), end: begin.Add(time.Duration(to) * time.Millisecond)}
	}
	for name, c := range map[string]struct {
		keys []playedKey
		want string
	}{
		"nothing":                       {nil, ""},
		"most of the time":              {[]playedKey{held(57, 0, 300), held(60, 0, 1000), held(64, 0, 300), held(53, 300, 1000), held(57, 301, 1000)}, "F"},
		"a bass note before it":         {[]playedKey{held(45, 0, 1000), held(57, 700, 1000), held(60, 700, 1000), held(64, 700, 1000)}, "Am"},
		"one key after the other":       {[]playedKey{held(48, 0, 240), held(52, 250, 490), held(55, 500, 740)}, ""},
		"one low note":                  {[]playedKey{held(45, 0, 900)}, ""},
		"a melody":                      {[]playedKey{held(76, 0, 900)}, ""},
		"two short notes":               {[]playedKey{held(45, 0, 120), held(52, 0, 120)}, "A5"},
		"a low melody":                  {[]playedKey{held(45, 0, 400), held(52, 300, 700), held(48, 650, 1000)}, ""},
		"two notes":                     {[]playedKey{held(45, 0, 900), held(52, 0, 900)}, "A5"},
		"before and after the half bar": {[]playedKey{held(45, -500, 0), held(48, 1000, 1500)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, _ := chordIn(c.keys, begin, begin.Add(time.Second)); got != c.want {
				t.Errorf("the chord is %q, want %q", got, c.want)
			}
		})
	}
}
