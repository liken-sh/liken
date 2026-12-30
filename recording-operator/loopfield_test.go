package main

// Choosing a bar of the chord loop, and typing or playing its chord.

import (
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// withLoop is a clock that stands, with a loop.
func withLoop(t *testing.T, bars ...string) *evening {
	e := withClock(t)
	if len(bars) > 0 {
		e.f.clock.wanted.Loop = &recording.Loop{Bars: bars}
	}
	return e
}

func TestWhatSomebodyTypesIsTheLoop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before []string
		keys   string
		want   string
	}{
		"four bars":                     {nil, "right a m right f right c , g right g enter", "Am|F|C G|G"},
		"sharps, flats, and a bass":     {nil, "right f shift+3 m 7 right b b right c / e right d / f shift+3 enter", "F#m7|Bb|C/E|D/F#"},
		"a capital letter":              {nil, "right shift+a m enter", "Am"},
		"a flat fifth":                  {nil, "right b m 7 b 5 enter", "Bm7b5"},
		"the first letter replaces":     {[]string{"Am", "F"}, "right d m enter", "Dm|F"},
		"a comma keeps the first chord": {[]string{"Am", "F"}, "right , g enter", "Am G|F"},
		"a comma after the last bar":    {[]string{"Am", "F"}, "left right , g enter", "Am|F|F G"},
		"left is the last bar":          {[]string{"Am", "F"}, "left g enter", "Am|G"},
		"left and left again":           {[]string{"Am", "F"}, "left left g enter", "G|F"},
		"no change":                     {[]string{"Am", "F"}, "right right right enter", "Am|F"},
		"never two empty bars":          {nil, "right a right right right right right f enter", "A||F"},
		"an empty bar in a new loop":    {nil, "right a m right right f enter", "Am||F"},
		"esc leaves the bar":            {[]string{"Am", "F"}, "right d esc", "Am|F"},
		"esc keeps the bars before":     {[]string{"Am", "F"}, "right d right e esc", "D|F"},
		"backspace empties a bar":       {[]string{"Am", "F"}, "right backspace enter", "|F"},
		"and removes an empty last one": {[]string{"Am", "F"}, "left backspace backspace enter", "Am"},
		"and a whole loop":              {[]string{"Am", "F"}, "left backspace backspace backspace enter", ""},
		"backspace takes a letter back": {nil, "right a m backspace 7 enter", "A7"},
		"a name that isn't complete":    {nil, "right a m a enter", ""},
		"a letter that fits nowhere":    {nil, "right a x m enter", "Am"},
		"the wrong first letter":        {nil, "right h a enter", "A"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, c.before...)
			e.key(strings.Fields(c.keys)...)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

func TestWhatThePageSaysAboutAWrongChord(t *testing.T) {
	t.Parallel()
	for keys, want := range map[string]string{
		"right h":                         `No chord begins with "h". Type a letter from A to G first, as in Am, F#m7, or C/E`,
		"right a m x":                     `There is no chord "Amx". After the letter come #, b, m, 7, maj7, sus4, or dim, as in Am, F#m7, or C/E`,
		"right a m a enter":               `"Ama" isn't a chord yet. Go on typing, or press backspace`,
		"right a m a j":                   "",
		"right a m a ,":                   `"Ama" isn't a chord yet. Complete it before the comma`,
		"right a , g ,":                   "A bar has room for two chords. Press → for the next bar",
		"right ,":                         "Type the chord of the first half before the comma",
		"right a right right right right": "Bar 2 is empty already. Type a chord for bar 3, or press enter",
		"right right":                     "Type a chord for bar 1, as in Am, F#m7, or C/E, or play it",
	} {
		t.Run(keys, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t)
			e.key(strings.Fields(keys)...)
			if got := e.message(); got != want {
				t.Errorf("the page says %q, want %q", got, want)
			}
		})
	}
}

func TestTheLongestLoop(t *testing.T) {
	t.Parallel()
	e := withLoop(t, strings.Split(strings.Repeat("Am|", 31)+"F", "|")...)
	e.key("left", "g", "right", "right")
	if got := e.f.clock.loopNow().Bars; len(got) != 32 || got[31] != "G" || e.message() != "A loop has room for 32 bars" {
		t.Errorf("the loop has %d bars, and the page says %q", len(got), e.message())
	}
}

// The bar that plays keeps its place when the loop gets longer.
func TestABarMoreWhileTheClockRuns(t *testing.T) {
	t.Parallel()
	e := at120(t, "Am", "F")
	e.key("left", "right", "g", "enter")
	if got, want := loopOf(e), "Am|F|G from 3"; got != want {
		t.Errorf("in bar 3, which was the first one of the loop, it is %q, want %q", got, want)
	}
	if now := e.drawn().Loop.Now; now == nil || now.Bar != 1 {
		t.Errorf("the page shows %+v, want bar 1", now)
	}
}

// Four chords on the keys are a loop of four bars.
func TestSomebodyPlaysTheBarsOneByOne(t *testing.T) {
	t.Parallel()
	e := withLoop(t)
	e.key("right")
	for _, name := range []string{"Am", "F", "C", "G"} {
		e.holds(chordKeys[name]...)
		e.wait(200 * time.Millisecond)
		if typing := e.drawn().Loop.Typing; typing == nil || typing.Text != name {
			t.Errorf("while somebody holds %s, the page shows %+v", name, typing)
		}
		e.letsGo()
		e.wait(100 * time.Millisecond)
	}
	e.key("enter")
	if got, want := loopOf(e), "Am|F|C|G"; got != want {
		t.Errorf("the loop is %q, want %q", got, want)
	}
}

func TestOnlyOneChordGoesIntoTheLoopWhileTheClockRuns(t *testing.T) {
	t.Parallel()
	e := at120(t, "Am", "F")
	e.key("left")
	for _, name := range []string{"C", "G"} {
		e.holds(chordKeys[name]...)
		e.wait(200 * time.Millisecond)
		e.letsGo()
		e.wait(100 * time.Millisecond)
	}
	if got, want := loopOf(e), "Am|C"; got != want || e.p.chords != nil {
		t.Errorf("the loop is %q, want %q. Is a bar chosen: %v", got, want, e.p.chords != nil)
	}
}

// A single note is a melody.
func TestAMelodyChangesNoBar(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		evening func(t *testing.T, bars ...string) *evening
		keys    []int
	}{
		"a high one":                   {withLoop, []int{69, 71, 72}},
		"a low one":                    {withLoop, []int{45, 48, 50}},
		"a low one while it all plays": {at120, []int{45, 48, 50}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := c.evening(t, "Am", "F")
			e.key("right")
			for _, key := range c.keys {
				e.holds(key)
				e.wait(300 * time.Millisecond)
				e.letsGo()
				e.wait(50 * time.Millisecond)
			}
			if got := loopOf(e); got != "Am|F" {
				t.Errorf("the loop is %q", got)
			}
		})
	}
}

// The page shows the chord while the keys are down, so it's saved then too.
func TestAKeyWhileTheChordIsStillDown(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{"enter": "C|F", "right": "C|F", "left": "C|F", "space": "C|F", "esc": "Am|F"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, "Am", "F")
			e.key("right")
			e.wait(50 * time.Millisecond)
			e.holds(chordKeys["C"]...)
			e.wait(500 * time.Millisecond)
			e.key(key)
			e.wait(300 * time.Millisecond)
			e.letsGo()
			e.wait(300 * time.Millisecond)
			if got := loopOf(e); got != want {
				t.Errorf("the loop is %q, want %q", got, want)
			}
		})
	}
}

// Most people let go of a chord when the next one is down already.
func TestFourChordsWithoutAPause(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		evening *evening
		want    string
	}{
		"the clock stands": {withLoop(t), "Am|F|C|G"},
		"the clock runs":   {at120(t, "C", "G"), "C|Am"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := c.evening
			e.key("left")
			before := 0
			for _, name := range []string{"Am", "F", "C", "G"} {
				for _, key := range chordKeys[name] {
					e.struck = append(e.struck, playedKey{key: key, start: e.f.now, down: true})
				}
				e.wait(50 * time.Millisecond)
				for index := range before {
					if e.struck[index].down {
						e.struck[index].end, e.struck[index].down = e.f.now, false
					}
				}
				before = len(e.struck)
				e.wait(800 * time.Millisecond)
			}
			e.letsGo()
			e.wait(200 * time.Millisecond)
			if got := loopOf(e); got != c.want {
				t.Errorf("the loop is %q, want %q", got, c.want)
			}
		})
	}
}

// Somebody hits the space bar just before the bar closes by itself, or while → opens it.
func TestTheSpaceBarAtTheMomentWhenABarOpensOrCloses(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pad  bool
		ago  time.Duration
		page string
		keys []string
	}{
		"a pad, as it closes":     {true, 50 * time.Millisecond, pageChords, nil},
		"the key, as it closes":   {false, 0, pageChords, nil},
		"a pad, as it opens":      {true, 0, pageMain, []string{"right"}},
		"the key, as it opens":    {false, 0, pageMain, []string{"right"}},
		"the key, as enter saves": {false, 0, pageChords, []string{"right", "enter"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, "Am")
			if c.keys == nil {
				e.key("right")
				e.wait(10 * time.Second)
			}
			e.key(c.keys...)
			e.carry(e.p.press(e.f, keyPress{code: spaceBar, pad: c.pad, page: c.page, at: e.f.now.Add(-c.ago)}))
			if n := len(effectsOf[pressRoom](e)); n != 1 {
				t.Errorf("the space bar did %d presses", n)
			}
		})
	}
}

// Only the pads: J on the keyboard can be a letter of maj7.
func TestThePadForJAsABarCloses(t *testing.T) {
	t.Parallel()
	e := withLoop(t, "Am")
	e.key("right")
	e.wait(10 * time.Second)
	k := keyNamed("j")
	k.page, k.pad, k.at = pageChords, true, e.f.now.Add(-50*time.Millisecond)
	e.carry(e.p.press(e.f, k))
	if e.f.clock.wanted.StartAt == "" {
		t.Error("the pad for J did nothing")
	}
}

// manyNotes plays quick notes with one hand, each a little longer than the next one waits.
func manyNotes(e *evening, count int) {
	from := e.p.chords.since
	for index := range count {
		at := from.Add(time.Duration(index) * 66 * time.Millisecond)
		e.struck = append(e.struck, playedKey{key: 72 + index*7%12, start: at, end: at.Add(80 * time.Millisecond)})
	}
	e.f.now = from.Add(time.Duration(count) * 66 * time.Millisecond)
}

func TestAChordUnderManyNotes(t *testing.T) {
	t.Parallel()
	e := withLoop(t, "C")
	e.key("right")
	e.holds(chordKeys["Am"]...)
	manyNotes(e, 100)
	e.p.hearChosen(e.f)
	if got := loopOf(e); got != "C" || e.p.chords.bar != 0 {
		t.Errorf("the chord is still down, the loop is %q, and bar %d is open", got, e.p.chords.bar+1)
	}
	if notes := e.p.chords.newest(e.f.played()); len(notes) > chosenNotes+3 || !notes[0].down {
		t.Errorf("the page looks at %d notes, and the first one is down: %v", len(notes), notes[0].down)
	}
}

func BenchmarkAnOpenBar(b *testing.B) {
	e := withLoop(&testing.T{}, "Am")
	e.key("right")
	manyNotes(e, 150)
	e.struck[len(e.struck)-1].down = true
	for b.Loop() {
		e.p.hearChosen(e.f)
	}
}

// Whoever hits a pad by mistake while the band plays would have the next chord in the loop.
func TestAPadOpensABarOnlyWhileTheClockStands(t *testing.T) {
	t.Parallel()
	for _, pad := range []string{"left", "right"} {
		e := at120(t, "Am", "F")
		e.pad(pad)
		e.holds(chordKeys["C"]...)
		e.wait(500 * time.Millisecond)
		says := e.message()
		e.letsGo()
		e.wait(100 * time.Millisecond)
		if got := loopOf(e); got != "Am|F" || says != "Stop the clock to choose a bar with a pad, or press ← or → on the computer keyboard" {
			t.Errorf("after a hit of the pad for %s, the loop is %q, and the page says %q", pad, got, says)
		}
	}
	e := withLoop(t, "Am", "F")
	if e.pad("right"); e.p.chords == nil {
		t.Error("the pad for → opens no bar while the clock stands")
	}
}

func TestJInAnOpenBarStopsTheClock(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keys        string
		stops, open bool
		want        string
	}{
		"nobody typed":       {"right j", true, false, "Am|F"},
		"after a chord":      {"left g j", true, false, "Am|G"},
		"as a letter of maj": {"left g m a j 7 enter", false, false, "Am|Gmaj7"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := at120(t, "Am", "F")
			e.key(strings.Fields(c.keys)...)
			if got := loopOf(e); got != c.want || (e.f.clock.wanted.StartAt == "") != c.stops || (e.p.chords != nil) != c.open {
				t.Errorf("the loop is %q, the clock's start %q, and a bar is open: %v", got, e.f.clock.wanted.StartAt, e.p.chords != nil)
			}
		})
	}
}

func TestTheSpaceBarSaysThatHalfAChordIsLost(t *testing.T) {
	t.Parallel()
	e := withLoop(t, "Am")
	e.key("right", "f", "m", "a", "space")
	if got, want := e.message(), `"Fma" isn't saved: it isn't a chord yet`; got != want || len(effectsOf[pressRoom](e)) != 1 {
		t.Errorf("the page says %q, want %q, and this went out: %v", got, want, e.did)
	}
}

func TestAnOpenBarClosesByItself(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ keys, want, says string }{
		"with a chord":         {"right f", "F", ""},
		"with half of a chord": {"right f m a", "Am", `"Fma" isn't saved: it isn't a chord yet`},
		"without a letter":     {"right", "Am", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, "Am")
			e.key(strings.Fields(c.keys)...)
			e.wait(9900 * time.Millisecond)
			open := e.p.chords != nil
			e.wait(200 * time.Millisecond)
			if got := loopOf(e); !open || e.p.chords != nil || got != c.want || e.message() != c.says {
				t.Errorf("the loop is %q and the page says %q, want %q and %q", got, e.message(), c.want, c.says)
			}
			// Somebody still types.
			before := len(e.did)
			e.key("m", "5")
			if len(e.did) != before {
				t.Errorf("a late letter did %v", e.did[before:])
			}
			e.key("space")
			if len(effectsOf[pressRoom](e)) != 1 {
				t.Error("the space bar didn't record")
			}
		})
	}
}

func TestTheSpaceBarAndThePadsWorkInAnOpenBar(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		press func(e *evening)
		did   func(e *evening) bool
		want  string
	}{
		"the space bar":              {func(e *evening) { e.key("space") }, func(e *evening) bool { return len(effectsOf[pressRoom](e)) == 1 && e.p.chords == nil }, "F|G"},
		"a pad for J":                {func(e *evening) { e.pad("j") }, func(e *evening) bool { return e.f.clock.wanted.StartAt != "" && e.p.chords == nil }, "F|G"},
		"J":                          {func(e *evening) { e.key("j") }, func(e *evening) bool { return e.f.clock.wanted.StartAt != "" && e.p.chords == nil }, "F|G"},
		"a pad for esc":              {func(e *evening) { e.pad("esc") }, func(e *evening) bool { return e.p.chords == nil }, "Am|G"},
		"a pad for →":                {func(e *evening) { e.pad("right") }, func(e *evening) bool { return e.p.chords != nil && e.p.chords.bar == 1 }, "F|G"},
		"a pad for backspace, twice": {func(e *evening) { e.pad("backspace"); e.pad("backspace") }, func(e *evening) bool { return e.p.chords != nil }, "|G"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, "Am", "G")
			e.key("right", "f")
			c.press(e)
			if got := loopOf(e); !c.did(e) || got != c.want {
				t.Errorf("the loop is %q, want %q, and this went out: %v", got, c.want, e.did)
			}
		})
	}
}

func (e *evening) pad(name string) {
	k := keyNamed(name)
	k.page, k.pad, k.at = e.p.id(), true, e.f.now
	e.carry(e.p.press(e.f, k))
}

func TestAKeyboardThatIsGoneClosesTheBar(t *testing.T) {
	t.Parallel()
	e := withLoop(t, "Am")
	e.key("right", "f")
	e.f.keyboardLost = true
	e.wait(100 * time.Millisecond)
	if got := loopOf(e); got != "F" || e.p.chords != nil {
		t.Errorf("the loop is %q, and a bar is chosen: %v", got, e.p.chords != nil)
	}
}
