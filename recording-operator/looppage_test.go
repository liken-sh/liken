package main

// The chord loop as the live view shows it.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// loopLine says what the page has of the loop: its bars, > before the chord that plays, + before
// the next one, and what somebody types in brackets.
func loopLine(l *picturedLoop) string {
	if l == nil {
		return "nothing"
	}
	var bars []string
	for bar, names := range l.Bars {
		var words []string
		for index, name := range names {
			at := picturedChord{bar + 1, index + 1}
			switch {
			case l.Now != nil && *l.Now == at:
				name = ">" + name
			case l.Next != nil && *l.Next == at:
				name = "+" + name
			}
			words = append(words, name)
		}
		if len(names) == 0 {
			words = append(words, "?")
			switch {
			case l.Now != nil && l.Now.Bar == bar+1:
				words = []string{">?"}
			case l.Next != nil && l.Next.Bar == bar+1:
				words = []string{"+?"}
			}
		}
		bars = append(bars, strings.Join(words, " "))
	}
	line := strings.Join(bars, "|")
	if l.Typing != nil {
		line += fmt.Sprintf(" [%d %s]", l.Typing.Bar, l.Typing.Text)
	}
	if l.Off {
		line += " off"
	}
	if l.Taught {
		line += " taught"
	}
	return line
}

func TestTheLoopOnTheLiveView(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		evening func(t *testing.T) *evening
		want    string
	}{
		"no loop":          {func(t *testing.T) *evening { return withClock(t) }, "nothing"},
		"the clock stands": {func(t *testing.T) *evening { return withLoop(t, "Am", "F") }, "Am|F"},
		"count-in": {func(t *testing.T) *evening {
			e := withLoop(t, "Am", "F")
			e.key("j")
			e.wait(time.Second)
			return e
		}, "+Am|F"},
		"the first half of a bar": {func(t *testing.T) *evening {
			e := at120(t, "Am", "F", "C G", "G")
			return e
		}, "Am|F|>C +G|G"},
		"the second half": {func(t *testing.T) *evening {
			e := at120(t, "Am", "F", "C G", "G")
			e.wait(1100 * time.Millisecond)
			return e
		}, "+Am|F|C >G|G"},
		"the end of the loop": {func(t *testing.T) *evening { return at120(t, "Am", "F", "C") }, "+Am|F|>C"},
		"begins in bar 2": {func(t *testing.T) *evening {
			e := at120(t, "Am", "F", "C")
			e.f.clock.wanted.Loop.Begins = &recording.LoopBegin{StartAt: e.f.clock.wanted.StartAt, Bar: 2}
			return e
		}, "Am|>F|+C"},
		"began in bar 2 of another start": {func(t *testing.T) *evening {
			e := at120(t, "Am", "F", "C")
			e.f.clock.wanted.Loop.Begins = &recording.LoopBegin{StartAt: "2026-12-20T20:00:00.000Z", Bar: 2}
			return e
		}, "+Am|F|>C"},
		"a chord that goes on":        {func(t *testing.T) *evening { return at120(t, "Am", "", "", "F") }, "Am|Am|>Am|+F"},
		"goes on from the end":        {func(t *testing.T) *evening { return at120(t, "", "Am") }, ">Am|Am"},
		"off":                         {func(t *testing.T) *evening { e := at120(t, "Am", "F"); e.key("shift+l"); return e }, "Am|F off"},
		"somebody chose a bar":        {func(t *testing.T) *evening { e := withLoop(t, "Am", "F"); e.key("right"); return e }, "Am|F [1 Am]"},
		"somebody types a new bar":    {func(t *testing.T) *evening { e := withLoop(t, "Am"); e.key("right", "right", "f", "m"); return e }, "Am [2 Fm]"},
		"the first bar of a new loop": {func(t *testing.T) *evening { e := withLoop(t); e.key("right"); return e }, " [1 ]"},
		"before the first taught bar": {func(t *testing.T) *evening { e := at120(t, "Am"); e.key("shift+l", "shift+l", "l", "right"); return e }, "+?|? taught"},
		"in the second taught bar": {func(t *testing.T) *evening {
			e := at120(t)
			e.key("l")
			e.wait(2 * time.Second)
			e.playsHalves("Am", "F")
			e.wait(100 * time.Millisecond)
			return e
		}, "Am F|>?|?|? taught"},
		"while somebody holds a chord": {func(t *testing.T) *evening {
			e := at120(t)
			e.key("l")
			e.wait(2 * time.Second)
			e.playsHalves("Am", "Am", "C")
			e.holds(chordKeys["G"]...)
			e.wait(100 * time.Millisecond)
			return e
		}, "Am|C >G|?|? taught"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := c.evening(t)
			if got := loopLine(e.drawn().Loop); got != c.want {
				t.Errorf("the page has %q, want %q", got, c.want)
			}
		})
	}
}

// A loop never moves a row.
func TestTheRowsAreTheSameWithALoop(t *testing.T) {
	t.Parallel()
	if with, without := fmt.Sprint(withLoop(t, "Am").drawn().Rows), fmt.Sprint(withClock(t).drawn().Rows); with != without {
		t.Errorf("the rows are\n%s\nand not\n%s", with, without)
	}
}
