package main

// The chords of the inputs on the live view.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// plays is a song whose chords last 2 seconds each, half a second after the last change.
func (e *evening) plays2s(past string, now, next string) {
	e.f.chords = heardChords{{input: "phone", heardAt: e.f.now, now: now, from: e.f.now.Add(-500 * time.Millisecond), soundedAt: e.f.now, next: next}}
	if next != "" {
		e.f.chords[0].at = e.f.now.Add(1500 * time.Millisecond)
	}
	names := strings.Fields(past)
	for index, name := range names {
		to := e.f.chords[0].from.Add(-time.Duration(len(names)-1-index) * 2 * time.Second)
		e.f.chords[0].past = append(e.f.chords[0].past, pastChord{name, to.Add(-2 * time.Second), to})
	}
}

// fourBars is Am, F, C with G, G at 120 beats per minute, and so many beats of it are over.
func (e *evening) fourBars(beats float64) {
	e.f.chords[0].form = &songForm{
		halves: []string{"Am", "", "F", "", "C", "G", "", ""},
		began:  e.f.now.Add(-time.Duration(beats * float64(time.Second) / 2)), bar: 2 * time.Second, middle: .5,
	}
}

// twelveBars is a blues in E at 120 beats per minute, and so many bars of it are over.
func (e *evening) twelveBars(over float64) {
	form := &songForm{began: e.f.now.Add(-time.Duration(over * 2 * float64(time.Second))), bar: 2 * time.Second, middle: .5}
	for _, name := range strings.Fields("E7 E7 E7 E7 A7 A7 E7 E7 B7 A7 E7 B7") {
		form.halves = append(form.halves, name, "")
	}
	e.f.chords[0].form = form
}

// timed adds how much of the lit block is over, and how long that takes.
func timed(e *evening, l *picturedLoop) string {
	line := loopLine(l)
	if l == nil {
		return line
	}
	if l.From != nil {
		now := milliseconds(e.f.now.Sub(e.f.began))
		line += fmt.Sprintf(" %.1f of %.1f s", (now-*l.From)/1000, (*l.Until-*l.From)/1000)
	}
	return line
}

func TestTheChordsOfASongOnTheLiveView(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		do   func(e *evening)
		want string
	}{
		"no program":            {func(*evening) {}, "nothing"},
		"the next one is sure":  {func(e *evening) { e.plays2s("Dm G C", "Am", "F") }, "G|C|>Am|+F 0.5 of 2.0 s"},
		"nobody knows the next": {func(e *evening) { e.plays2s("G C", "Am", "") }, "G|C|>Am|?"},
		"nobody knows this one": {func(e *evening) {
			e.plays2s("G C", "", "")
			e.f.now = e.f.now.Add(chordStays)
		}, "?|G|C|?"},
		"the first chord": {func(e *evening) { e.plays2s("", "Am", "") }, "?|?|>Am|?"},
		"before the first chord": {func(e *evening) {
			e.plays2s("", "", "Am")
			e.f.chords[0].soundedAt = time.Time{}
		}, "?|?|?|+Am"},
		"before the first chord, and it didn't come": {func(e *evening) {
			e.plays2s("", "", "Am")
			e.f.chords[0].soundedAt, e.f.chords[0].at = time.Time{}, e.f.now
		}, "nothing"},
		"the next song after a rest": {func(e *evening) {
			e.plays2s("G C", "", "Am")
			e.f.chords[0].from, e.f.chords[0].soundedAt = time.Time{}, e.f.now.Add(-songRests)
			for index := range e.f.chords[0].past {
				e.f.chords[0].past[index].to = e.f.chords[0].past[index].to.Add(-songRests)
			}
		}, "?|?|?|+Am"},
		"a chord from the song before": {func(e *evening) {
			e.plays2s("G C", "Am", "")
			e.f.chords[0].past[0].to = e.f.chords[0].past[1].from.Add(-songRests)
		}, "?|C|>Am|?"},
		"a short rest": {func(e *evening) {
			e.plays2s("G C", "", "")
			e.f.chords[0].from, e.f.chords[0].soundedAt = time.Time{}, e.f.now.Add(-time.Second)
		}, "?|G|>C|?"},
		"a longer rest": {func(e *evening) {
			e.plays2s("G C", "", "")
			e.f.chords[0].from, e.f.chords[0].soundedAt = time.Time{}, e.f.now
			e.f.now = e.f.now.Add(chordStays)
		}, "?|G|C|?"},
		"the end of the song": {func(e *evening) {
			e.plays2s("G C", "", "")
			e.f.chords[0].from, e.f.chords[0].soundedAt = time.Time{}, e.f.now.Add(-songRests)
		}, "nothing"},
		"a form": {func(e *evening) {
			e.plays2s("G C", "Am", "F")
			e.fourBars(1)
		}, ">Am|+F|C G|G 0.5 of 2.0 s"},
		"the second half of a bar": {func(e *evening) {
			e.plays2s("Am F C", "G", "Am")
			e.fourBars(10)
		}, "+Am|F|C >G|G 1.0 of 2.0 s"},
		"a form, and nobody is sure of the next chord": {func(e *evening) {
			e.plays2s("G C", "Am", "")
			e.fourBars(1)
		}, ">Am|F|C G|G 0.5 of 2.0 s"},
		"a form, and the next chord is another one": {func(e *evening) {
			e.plays2s("G C", "Am", "D")
			e.fourBars(1)
		}, ">Am|F|C G|G 0.5 of 2.0 s"},
		"the next pass of a form": {func(e *evening) {
			e.plays2s("G C", "Am", "F")
			e.fourBars(17)
		}, ">Am|+F|C G|G 0.5 of 2.0 s"},
		"a form from long ago": {func(e *evening) {
			e.plays2s("G C", "Am", "F")
			e.fourBars(32)
		}, "G|C|>Am|+F 0.5 of 2.0 s"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEvening(t)
			c.do(e)
			if got := timed(e, e.drawn().Loop); got != c.want {
				t.Errorf("the line is %q, want %q", got, c.want)
			}
		})
	}
}

// People look at the line now and then. A name that comes and goes, and a line that jumps
// at each of them, would say that the chord changed.
func TestANameThatIsUnsureForAMoment(t *testing.T) {
	t.Parallel()
	second := func(seconds float64) time.Duration { return time.Duration(seconds * float64(time.Second)) }
	// The chords of a song with the second at which each of them begins. A chord ends when
	// the next one begins, and "?" is the time in which nobody is sure.
	for title, c := range map[string]struct {
		song string
		next string
		want string
	}{
		"it goes away":                                          {"G0 C2 Am4 ?6", "", "G|C|>Am|?"},
		"the next chord is known all along":                     {"G0 C2 Am4 ?6", "F", "G|C|>Am|+F 3.0 of 5.0 s"},
		"the same chord goes on":                                {"G0 C2 Am4 ?6", "Am", "G|C|>Am|?"},
		"it comes back":                                         {"G0 C2 Am4 ?5 Am6", "F", "G|C|>Am|+F 3.0 of 5.0 s"},
		"another one comes":                                     {"G0 C2 Am4 ?5 F6", "", "C|Am|>F|?"},
		"it went away in a chord of before":                     {"G0 C1 ?2 C3 Am6", "", "G|C|>Am|?"},
		"it was away for longer":                                {"G0 C2 Am3 ?4 Am6", "", "C|Am|>Am|?"},
		"it is unknown for longer":                              {"G0 C2 Am4 ?5", "", "G|C|Am|?"},
		"the third is known after the root":                     {"G0 C2 A5@4 Am6", "", "G|C|>Am|?"},
		"the third isn't known any more":                        {"G0 C2 Am4 A5@6", "", "G|C|>A5|?"},
		"the root stays, and the chord goes":                    {"G0 C2 A4 Am6", "", "C|A|>Am|?"},
		"it is unknown for longer, and the next chord is known": {"G0 C2 Am4 ?5", "F", "G|C|Am|+F"},
		"only the next chord is known":                          {"?6", "F", "?|?|?|+F"},
		"a song that begins":                                    {"?6", "", "nothing"},
	} {
		t.Run(title, func(t *testing.T) {
			t.Parallel()
			e := newEvening(t)
			begins := e.f.now.Add(-second(7))
			e.f.chords = heardOf(begins, c.song)
			e.f.chords[0].soundedAt = e.f.now
			if c.next != "" {
				e.f.chords[0].next, e.f.chords[0].at = c.next, begins.Add(second(9))
			}
			if got := timed(e, e.drawn().Loop); got != c.want {
				t.Errorf("the line is %q, want %q", got, c.want)
			}
		})
	}
}

// songOf reads chords such as "G0 A5@2 ?4", with the seconds at which they begin.
func songOf(begins time.Time, song string) songChords {
	heard := songChords{input: "phone"}
	for _, each := range strings.Fields(song) {
		seconds := float64(each[len(each)-1] - '0')
		name := strings.TrimSuffix(strings.TrimSuffix(each[:len(each)-1], "@"), "?")
		from := begins.Add(time.Duration(seconds * float64(time.Second)))
		if heard.now != "" {
			heard.past = append(heard.past, pastChord{heard.now, heard.from, from})
		}
		heard.now, heard.from = name, from
	}
	return heard
}

func heardOf(begins time.Time, song string) heardChords { return heardChords{songOf(begins, song)} }

// The order of the inputs in the Recorder decides whose chords these are, and nothing else.
func TestTheLineIsOfTheFirstInputThatSounds(t *testing.T) {
	t.Parallel()
	of := func(e *evening, input, now string, ago time.Duration) songChords {
		return songChords{input: input, now: now, from: e.f.now.Add(-ago - time.Second), soundedAt: e.f.now.Add(-ago)}
	}
	for name, c := range map[string]struct {
		inputs func(e *evening) heardChords
		want   string
	}{
		"both":            {func(e *evening) heardChords { return heardChords{of(e, "guitar", "Am", 0), of(e, "phone", "F", 0)} }, "guitar ?|?|>Am|?"},
		"the other order": {func(e *evening) heardChords { return heardChords{of(e, "phone", "F", 0), of(e, "guitar", "Am", 0)} }, "phone ?|?|>F|?"},
		"only the second": {func(e *evening) heardChords { return heardChords{{input: "guitar"}, of(e, "phone", "F", 0)} }, "phone ?|?|>F|?"},
		"noise on the first, without a sure name": {func(e *evening) heardChords { return heardChords{of(e, "vocal", "", 0), of(e, "phone", "F", 0)} }, "phone ?|?|>F|?"},
		"a short rest of the first": {func(e *evening) heardChords {
			resting := of(e, "guitar", "", 0)
			resting.past = []pastChord{{"Am", e.f.now.Add(-5 * time.Second), e.f.now.Add(-3 * time.Second)}}
			return heardChords{resting, of(e, "phone", "F", 0)}
		}, "guitar ?|?|Am|?"},
		"noise after the last chord of the first": {func(e *evening) heardChords {
			noisy := of(e, "guitar", "", 0)
			noisy.past = []pastChord{{"Am", e.f.now.Add(-9 * time.Second), e.f.now.Add(-songRests)}}
			return heardChords{noisy, of(e, "phone", "F", 0)}
		}, "phone ?|?|>F|?"},
		"the next chord of the first": {func(e *evening) heardChords {
			return heardChords{{input: "phone", next: "G", at: e.f.now.Add(time.Second)}, of(e, "guitar", "Am", 0)}
		}, "phone ?|?|?|+G"},
		"nobody": {func(*evening) heardChords { return heardChords{{input: "guitar"}, {input: "phone"}} }, "nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEvening(t)
			e.f.chords = c.inputs(e)
			got := loopLine(e.drawn().Loop)
			if line := e.drawn().Loop; line != nil {
				got = line.Name + " " + got
			}
			if got != c.want {
				t.Errorf("the line is %q, want %q", got, c.want)
			}
		})
	}
}

// The clock plays the loop, and without the clock people play along to the song.
func TestTheLoopAndTheSongTakeTurns(t *testing.T) {
	t.Parallel()
	const song = "G|C|>Am|+F 0.5 of 2.0 s"
	for title, c := range map[string]struct {
		evening func(t *testing.T) *evening
		want    string
	}{
		"the clock stands": {func(t *testing.T) *evening { return withLoop(t, "Dm", "A7") }, song},
		"a loop that is off": {func(t *testing.T) *evening {
			e := withLoop(t, "Dm", "A7")
			e.f.clock.wanted.Loop.Off = true
			return e
		}, song},
		"no loop":        {func(t *testing.T) *evening { return withLoop(t) }, song},
		"the clock runs": {func(t *testing.T) *evening { return at120(t, "Dm", "A7") }, ">Dm|+A7 0.0 of 2.0 s"},
		"somebody types": {func(t *testing.T) *evening {
			e := withLoop(t, "Dm", "A7")
			e.key("right")
			return e
		}, "Dm|A7 [1 Dm]"},
	} {
		t.Run(title, func(t *testing.T) {
			t.Parallel()
			e := c.evening(t)
			e.plays2s("G C", "Am", "F")
			if got := timed(e, e.drawn().Loop); got != c.want {
				t.Errorf("the line is %q, want %q", got, c.want)
			}
			e.f.now = e.f.chords[0].soundedAt.Add(songRests)
			if got := loopLine(e.drawn().Loop); strings.Contains(got, "C") {
				t.Errorf("after the song, the line is %q", got)
			}
		})
	}
}

// Beside the chords of a song, people read the tempo of a clock that stands as the one of
// the song.
func TestTheTempoLeavesItsPlaceToTheSong(t *testing.T) {
	t.Parallel()
	const phone = "phone"
	for title, c := range map[string]struct {
		evening func(t *testing.T) *evening
		do      func(e *evening)
		want    string
	}{
		"a clock that stands": {func(t *testing.T) *evening { return withLoop(t) }, func(*evening) {}, phone},
		"a stored loop":       {func(t *testing.T) *evening { return withLoop(t, "Dm") }, func(*evening) {}, phone},
		"no clock":            {newEvening, func(*evening) {}, phone},
		"a clock that runs":   {func(t *testing.T) *evening { return at120(t) }, func(*evening) {}, "the clock"},
		"the song is over":    {func(t *testing.T) *evening { return withLoop(t) }, func(e *evening) { e.f.now = e.f.now.Add(songRests) }, "the tempo"},
	} {
		t.Run(title, func(t *testing.T) {
			t.Parallel()
			e := c.evening(t)
			e.plays2s("G C", "Am", "F")
			c.do(e)
			page := e.drawn()
			got := ""
			if page.Loop != nil {
				got = page.Loop.Name
			}
			if page.Tempo != "" {
				got += "the tempo"
			}
			if page.Clock != nil {
				got += "the clock"
			}
			if got != c.want {
				t.Errorf("the place of the tempo has %q, want %q", got, c.want)
			}
		})
	}
}

// A glance at the lit bar says how much of it is over.
func TestTheLitBarOfALoopHasItsTime(t *testing.T) {
	t.Parallel()
	e := at120(t, "Am", "F", "C G", "G")
	for _, want := range []string{"Am|F|>C +G|G 0.0 of 2.0 s", "+Am|F|C >G|G 1.0 of 2.0 s", "+Am|F|C G|>G 0.0 of 2.0 s"} {
		if got := timed(e, e.drawn().Loop); got != want {
			t.Errorf("the line is %q, want %q", got, want)
		}
		e.wait(time.Second)
	}
	e = at120(t)
	e.key("l")
	e.wait(2500 * time.Millisecond)
	if got := e.drawn().Loop; got.From == nil || *got.Until-*got.From != 2000 {
		t.Errorf("the bar that somebody teaches has no time: %+v", got)
	}
}

// While a splitter starts slowly, the next chord can be late, or have a time before the
// chord of now. It's due then, and the line below the lit block is full.
func TestANextChordThatIsLateIsDue(t *testing.T) {
	t.Parallel()
	for name, late := range map[string]time.Duration{"after the chord of now": 100 * time.Millisecond, "with it": 500 * time.Millisecond, "before it": 3 * time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEvening(t)
			e.plays2s("G C", "Am", "F")
			e.f.chords[0].at = e.f.now.Add(-late)
			line := e.drawn().Loop
			if got := loopLine(line); got != "G|C|>Am|+F" {
				t.Errorf("the line is %q", got)
			}
			now := milliseconds(e.f.now.Sub(e.f.began))
			if line.From == nil || *line.From >= *line.Until || *line.Until > now {
				t.Errorf("the lit block lasts from %v until %v, and now is %v", line.From, line.Until, now)
			}
		})
	}
}

// Every bar of a clock that nobody can see is without its time.
func TestABarWithoutAKnownPlaceHasNoTime(t *testing.T) {
	t.Parallel()
	for _, h := range []conductorHearing{{}, {beatsAt: time.Now()}, {beatsAt: time.Now(), tempo: recording.Tempo{BeatsPerMinute: 90}}} {
		if _, _, known := h.barTimes(); known {
			t.Errorf("the bar of %+v has a time", h)
		}
	}
}
