package main

// Teaching a loop with an input that has only its sound, such as a guitar. The chord finder is
// sure of a chord some time after it began.

import (
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// strummed is a chord of an evening on one input.
type strummed struct {
	name     string
	from, to time.Time
}

// guitarist plays on an input of the chord finder, which knows each chord a while after it began.
type guitarist struct {
	e       *evening
	input   int
	unsure  time.Duration
	strikes []strummed
}

func (e *evening) withInputs(names ...string) {
	e.f.chords = nil
	for _, name := range names {
		e.f.chords = append(e.f.chords, songChords{input: name})
	}
}

// plays strikes a chord for each half bar of a second, and - lets the last one ring.
func (g *guitarist) plays(names ...string) {
	for _, name := range names {
		if name != "-" {
			if last := len(g.strikes) - 1; last >= 0 {
				g.strikes[last].to = g.e.f.now
			}
			g.strikes = append(g.strikes, strummed{name: name, from: g.e.f.now})
		}
		g.listen(time.Second)
	}
}

// listen lets some time go by, in which the chord finder says what it knows.
func (g *guitarist) listen(d time.Duration) {
	for range int(d / (50 * time.Millisecond)) {
		now := g.e.f.now
		says := songChords{input: g.e.f.chords[g.input].input, heardAt: now, soundedAt: now}
		for _, each := range g.strikes {
			switch {
			case now.Sub(each.from) < g.unsure:
				says.from = each.from
			case each.to.IsZero():
				says.now, says.from = each.name, each.from
			default:
				says.past = append(says.past, pastChord{each.name, each.from, each.to})
			}
		}
		g.e.f.chords[g.input] = says
		g.e.wait(50 * time.Millisecond)
	}
}

func TestALoopFromAGuitar(t *testing.T) {
	t.Parallel()
	const quick, slow = 100 * time.Millisecond, 900 * time.Millisecond
	for name, c := range map[string]struct {
		unsure time.Duration
		before []string
		plays  string
		want   string
	}{
		"a chord for each bar":          {quick, nil, "Am - F - C - G -", "Am|F|C|G from 4"},
		"a finder that needs longer":    {slow, nil, "Am - F - C - G -", "Am|F|C|G from 4"},
		"two chords in a bar":           {slow, nil, "Am F F - C - C G", "Am F|F|C|C G from 4"},
		"a chord that rings for 2 bars": {slow, nil, "Am - - - F - - -", "Am|Am|F|F from 4"},
		"as long as the last loop":      {slow, []string{"C", "G"}, "Am - F -", "Am|F from 4"},
		"the only chord of the loop":    {slow, []string{"C"}, "- Am", "Am from 4"},
		"only something without a name": {time.Hour, []string{"C"}, "Am -", "C"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, c.before...)
			e.withInputs("guitar")
			g := guitarist{e: e, unsure: c.unsure}
			g.listen(500 * time.Millisecond)
			e.key("l")
			g.listen(1500 * time.Millisecond)
			g.plays(strings.Fields(c.plays)...)
			g.listen(2200 * time.Millisecond)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, and the page says %q, want %q", got, e.message(), c.want)
			}
		})
	}
}

// Somebody plays the guitar and somebody else the keyboard. For each half, the first input of the
// list that has a chord counts.
func TestALoopFromTwoInputs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		guitar int
		want   string
	}{
		"the guitar is first":   {0, "Am|G from 4"},
		"the keyboard is first": {1, "F|G from 4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "C", "C")
			keys := e.f.played
			e.withInputs("", "")
			e.f.chords[c.guitar].input, e.f.chords[1-c.guitar] = "guitar", songChords{input: "synth", keys: keys}
			g := guitarist{e: e, input: c.guitar, unsure: 700 * time.Millisecond}
			g.listen(500 * time.Millisecond)
			e.key("l")
			g.listen(1500 * time.Millisecond)
			e.holds(chordKeys["F"]...)
			g.plays("Am", "-")
			// The guitar rests, and the keyboard goes on.
			g.strikes[0].to = e.f.now
			e.holds(chordKeys["G"]...)
			g.listen(4200 * time.Millisecond)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, and the page says %q, want %q", got, e.message(), c.want)
			}
		})
	}
}

// The name of the last chord comes after the loop is complete. What somebody typed meanwhile stays.
func TestAChordThatIsLateForTheLoop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(e *evening)
		want   string
	}{
		"nobody touches the loop": {func(*evening) {}, "Am|F G from 4"},
		"somebody writes another": {func(e *evening) { e.f.clock.wanted.Loop = &recording.Loop{Bars: []string{"D", "E"}} }, "D|E"},
		"somebody turns it off":   {func(e *evening) { e.key("shift+l") }, "Am|F G from 4 off"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "C", "C")
			e.withInputs("guitar")
			g := guitarist{e: e, unsure: 1300 * time.Millisecond}
			g.listen(500 * time.Millisecond)
			e.key("l")
			g.listen(1500 * time.Millisecond)
			g.plays("Am", "-", "F", "G")
			g.listen(150 * time.Millisecond)
			if got, want := loopOf(e), "Am|F from 4"; got != want {
				t.Fatalf("right after the last bar, the loop is %q, want %q", got, want)
			}
			c.change(e)
			g.listen(2 * time.Second)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

// strummedOn is a chord on some strings, with its root an octave lower.
func strummedOn(name string) *tone {
	var strings []*tone
	for index, key := range append([]int{chordKeys[name][0] - 12}, chordKeys[name]...) {
		if name == "C" && index == 0 { // No string of a guitar is that low.
			key += 12
		}
		hertz := 440 * math.Pow(2, float64(key-69)/12)
		strings = append(strings, sine(hertz, -28), sine(2*hertz, -34), sine(3*hertz, -40))
	}
	return &tone{at: func(seconds float64) (sum float64) {
		for _, each := range strings {
			sum += each.at(seconds)
		}
		return sum
	}}
}

// The sound of an input comes all the way to the Recorder, through the real chord finder.
func TestControlTeachesALoopByEar(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil, func(w *world) {
			w.api.put(recordersKind, practice(withRoomClock, findingChords("vocal")))
			w.api.put(sequencersKind, drumsObject("desk"))
		})
		r.readyClock(t)
		wait(3 * second)
		r.types("l")
		wait(100 * time.Millisecond)
		run := r.clock(t).StartAt
		if run == "" {
			t.Fatalf("L didn't start the clock. The screen has %s", r.line(t))
		}
		r.clockSays(clockLineOf("running", run, 0))
		wait(2 * second)
		for bar, name := range []string{"Am", "F", "C", "G"} {
			r.clockSays(clockLineOf("running", run, bar+1))
			r.audio.plays(vocal, strummedOn(name))
			wait(2 * second)
		}
		r.clockSays(clockLineOf("running", run, 5))
		r.audio.plays(vocal, nil)
		wait(2 * second)
		if got := r.clock(t).Loop; got == nil || got.Learn != nil || strings.Join(got.Bars, "|") != "Am|F|C|G" {
			t.Errorf("the loop is %+v, want Am, F, C, and G", got)
		}
	})
}
