package main

// Teaching a loop in each meter, early, on the beat, and late.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// hand is how somebody plays: how late, and how long before the next chord they let go.
// A hold above 0 is how long each chord sounds instead.
type hand struct{ late, gap, hold time.Duration }

// taughtBy returns the loop that somebody teaches who plays each name for half a bar. An empty
// name leaves the chord before it down.
func taughtBy(t *testing.T, meter recording.Tempo, h hand, halves ...string) string {
	e := withClock(t)
	e.f.clock.wanted.Tempo = meter
	each := time.Duration(60 / meter.BeatsPerMinute * float64(time.Second))
	bar := time.Duration(meter.Beats) * each
	starts := func(half int) time.Duration {
		return time.Duration(half/2)*bar + time.Duration(half%2*((meter.Beats+1)/2))*each + h.late
	}
	var all []playedKey
	e.key("l")
	for e.f.clock.conductor.state != clockRunning {
		e.wait(50 * time.Millisecond)
	}
	first := e.clockFrom.Add(bar)
	for half, name := range halves {
		next := half + 1
		for next < len(halves) && halves[next] == "" {
			next++
		}
		start, end := starts(half), starts(next)-h.gap
		if h.hold > 0 {
			end = start + h.hold
		}
		for _, key := range chordKeys[name] {
			all = append(all, playedKey{key: key, start: first.Add(start), end: first.Add(end)})
		}
	}
	e.f.played = func() (now []playedKey) {
		for _, key := range all {
			if key.start.After(e.f.now) {
				continue
			}
			if key.end.After(e.f.now) {
				key.end, key.down = e.f.now, true
			}
			now = append(now, key)
		}
		return now
	}
	e.f.chords = heardChords{{input: "synth", keys: e.f.played}}
	for range 100000 {
		if e.f.clock.loopNow().Learn == nil {
			break
		}
		e.f.now = e.f.now.Add(10 * time.Millisecond)
		e.clockGoesOn()
		e.carry(e.p.tick(e.f))
	}
	return strings.Join(e.f.clock.loopNow().Bars, "|")
}

func TestALoopInEachMeter(t *testing.T) {
	t.Parallel()
	bars, halves := []string{"Am", "", "F", "", "C", "", "G"}, []string{"Am", "F", "C", "", "G", "C", "F"}
	for _, meter := range []struct {
		beats, unit int
		speed       float64
	}{{2, 4, 1}, {3, 4, 1}, {4, 4, 1}, {6, 8, 2}} {
		for _, quarters := range []float64{60, 90, 120, 180, 240} {
			tempo := recording.Tempo{BeatsPerMinute: quarters * meter.speed, Beats: meter.beats, Unit: meter.unit}
			t.Run(fmt.Sprintf("%d in %d at %v", meter.beats, meter.unit, tempo.BeatsPerMinute), func(t *testing.T) {
				t.Parallel()
				for _, late := range []time.Duration{-40, -20, 0, 20, 60} {
					for _, gap := range []time.Duration{0, 50} {
						h := hand{late: late * time.Millisecond, gap: gap * time.Millisecond}
						if got, want := taughtBy(t, tempo, h, bars...), "Am|F|C|G"; got != want {
							t.Errorf("%+v: %q, want %q", h, got, want)
						}
						if got, want := taughtBy(t, tempo, h, halves...), "Am F|C|G C|F"; got != want {
							t.Errorf("%+v, two chords in a bar: %q, want %q", h, got, want)
						}
					}
				}
			})
		}
	}
}

// The conductor plays no second chord in a bar of one beat.
func TestALoopWithBarsOfOneBeat(t *testing.T) {
	t.Parallel()
	for _, late := range []time.Duration{0, 60 * time.Millisecond} {
		got := taughtBy(t, recording.Tempo{BeatsPerMinute: 60, Beats: 1, Unit: 4}, hand{late: late}, "Am", "", "F", "", "C", "", "G")
		if want := "Am|F|C|G"; got != want {
			t.Errorf("%v late: %q, want %q", late, got, want)
		}
	}
}

// The line of the next bar can be late too, and the bar has no second half that could begin.
func TestALateLineInABarOfOneBeat(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.f.clock.wanted.Tempo = recording.Tempo{BeatsPerMinute: 60, Beats: 1, Unit: 4}
	e.key("l")
	for e.f.clock.conductor.state != clockRunning {
		e.wait(50 * time.Millisecond)
	}
	e.deafConductor = true // The lines come by hand.
	clock, late := &e.f.clock.conductor, 600*time.Millisecond
	line := func(bar int) {
		clock.hear(clockLine{State: clockRunning, Run: clock.run, Tempo: clock.tempo, Bar: &clockBar{Number: bar}}, e.f.now)
	}
	line(1)
	e.holds(chordKeys["Am"]...)
	e.wait(time.Second)
	for bar, name := range []string{"F", "C", "G"} {
		e.letsGo()
		e.holds(chordKeys[name]...)
		e.wait(late)
		line(bar + 2)
		e.wait(time.Second - late)
	}
	e.wait(late)
	line(5)
	e.wait(100 * time.Millisecond)
	if got, want := strings.Join(e.f.clock.loopNow().Bars, "|"), "Am|F|C|G"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

// Somebody strikes each chord a sixteenth early and lets go at once, so the end of the bar
// before has only the next chord.
func TestAShortChordThatComesEarly(t *testing.T) {
	t.Parallel()
	for _, beats := range []int{2, 4} {
		h := hand{late: -200 * time.Millisecond, hold: 400 * time.Millisecond}
		if got, want := taughtBy(t, recording.Tempo{BeatsPerMinute: 60, Beats: beats, Unit: 4}, h, "Am", "", "F", "", "C", "", "G"), "Am|F|C|G"; got != want {
			t.Errorf("%d in 4: %q, want %q", beats, got, want)
		}
	}
}
