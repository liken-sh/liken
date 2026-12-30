package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/midi-operator/clock"
	"github.com/liken-sh/liken/midi-operator/grid"
)

// velocityStep makes 126 of a 9, and 14 of a 1, as for the drums.
const velocityStep = 14

// A step is a note of the chord. The README describes each.
type step int

const (
	noStep step = iota
	root
	third
	fifth
	lowFifth
	seventh
	octave
	approach
)

var steps = map[string]step{
	"root": root, "third": third, "fifth": fifth, "low-fifth": lowFifth,
	"seventh": seventh, "octave": octave, "approach": approach,
}

// lowest is the open E string of a bass, and highest a D sharp on its G
// string.
const (
	lowest  = 28
	highest = 51
)

// key is the MIDI note of the step in a chord. The bass note has one place, in
// the lowest octave, and the rest is above it.
func (s step) key(c chord.Chord) byte {
	bottom := lowest + (c.Bass-lowest%12+12)%12
	above := func(interval int) int {
		return bottom + 1 + (c.Root+interval-bottom-1+144)%12
	}
	switch s {
	case third:
		if c.Third != 0 {
			return byte(above(c.Third))
		}
	case lowFifth:
		if low := above(c.Fifth) - 12; low >= lowest {
			return byte(low)
		}
	case seventh:
		if c.Seventh == 0 {
			return byte(bottom + 12)
		}
		return byte(above(c.Seventh))
	case octave:
		return byte(bottom + 12)
	case root:
		return byte(bottom)
	}
	// The fifth. It's also what leads to a chord that nobody knows, and to the
	// same root.
	return byte(above(c.Fifth))
}

// leadTo is the note a half step below the root of a chord, or below its other bass
// note. The lowest string has nothing below it, so there it's the note above.
func leadTo(c chord.Chord) byte {
	if to := root.key(c); to > lowest {
		return to - 1
	}
	return lowest + 1
}

// A pattern is the line of one text, cut into bars.
type pattern struct {
	name, style           string
	program               int
	beats, unit           int
	quarterNotesPerMinute int
	bars                  [][]point
}

// A point is a place in the bar where the bass has something to do: a note
// begins, or an eighth, where it takes the next chord. Its time is a tick of
// the clock, and the part of the next tick that has to pass after it, in
// 1/65536.
type point struct {
	tick     int
	after    int64
	eighth   bool
	step     step // or noStep
	velocity byte
	end      int  // the tick at which the note ends
	leads    bool // It leads to the chord of the next note, when that is another one.
}

// A sheet is what the lines have said so far.
type sheet struct {
	grid.Grid
	notes []note
}

// A note has the time of the grid.
type note struct {
	start, end int
	step       step
	velocity   byte
	name       string
	leads      bool
}

// parse reads the text of a pattern. text finds the lines of another pattern,
// for one that has a line such as "like texas-shuffle".
func parse(own string, text func(name string) (string, bool)) (pattern, error) {
	s := sheet{Grid: grid.New()}
	if err := s.lines(own, text, false); err != nil {
		return pattern{}, err
	}
	if s.Tempo == 0 {
		return pattern{}, errors.New("the pattern has no tempo, want a line such as: tempo 104")
	}
	if len(s.notes) == 0 {
		return pattern{}, errors.New("the pattern has no notes")
	}
	if 4*clock.TicksPerQuarterNote*s.Beats%s.Unit != 0 {
		return pattern{}, fmt.Errorf("a MIDI clock can't count a bar of %d/%d", s.Beats, s.Unit)
	}
	s.join()
	for i := 1; i < len(s.notes); i++ {
		if before, after := s.notes[i-1], s.notes[i]; after.start < before.end {
			return pattern{}, fmt.Errorf("%s begins in bar %d while %s sounds, and a bass plays one note at a time",
				after.name, after.start/s.BarLength()+1, before.name)
		}
	}
	return pattern{beats: s.Beats, unit: s.Unit, quarterNotesPerMinute: int(s.Tempo), bars: s.bars()}, nil
}

// join sorts the notes, and makes one of an approach and another step in the same
// place. That one leads to another chord, and is the other step before the same one.
func (s *sheet) join() {
	slices.SortFunc(s.notes, func(a, b note) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.step, b.step)) })
	var joined []note
	for _, each := range s.notes {
		if each.step == approach && len(joined) > 0 {
			before := &joined[len(joined)-1]
			if before.start == each.start && before.end == each.end && before.velocity == each.velocity {
				before.leads = true
				continue
			}
		}
		each.leads = each.step == approach
		joined = append(joined, each)
	}
	s.notes = joined
}

// lines reads a text. borrowed is true for the lines of another pattern, whose
// tempo and swing don't count.
func (s *sheet) lines(own string, text func(name string) (string, bool), borrowed bool) error {
	for number, line := range strings.Split(own, "\n") {
		line, _, _ = strings.Cut(line, "#")
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		if err := s.line(words[0], words[1:], text, borrowed); err != nil {
			return fmt.Errorf("line %d: %w", number+1, err)
		}
	}
	return nil
}

func (s *sheet) line(word string, rest []string, text func(name string) (string, bool), borrowed bool) error {
	if set := s.Setting(word); set != nil {
		if borrowed {
			other := grid.New()
			if other.Setting(word)(rest); word == "meter" && (other.Beats != s.Beats || other.Unit != s.Unit) {
				return fmt.Errorf("the meter is %d/%d, want %d/%d as in the pattern that borrows these lines", other.Beats, other.Unit, s.Beats, s.Unit)
			}
			return nil
		}
		if len(s.notes) > 0 {
			return fmt.Errorf("%s has to come before the first note", word)
		}
		return set(rest)
	}
	switch word {
	case "bar", "bars":
		return s.SetBars(rest)
	case "like":
		name := strings.Join(rest, " ")
		lines, ok := text(name)
		if !ok || borrowed {
			return fmt.Errorf("like %s names no pattern with lines of its own", name)
		}
		if len(s.notes) > 0 {
			return errors.New("like takes all lines of another pattern, so it can't come after a note")
		}
		if err := s.lines(lines, text, true); err != nil {
			return fmt.Errorf("like %s: %w", name, err)
		}
		return nil
	}
	which, ok := steps[word]
	if !ok {
		return fmt.Errorf("there's no step or setting named %q", word)
	}
	return s.steps(word, which, strings.Join(rest, ""))
}

// steps adds one line: one character for each step of the bar.
func (s *sheet) steps(name string, which step, line string) error {
	length, err := s.Step(name, len(line))
	if err != nil {
		return err
	}
	sounds := false
	for i, character := range line {
		switch {
		case character == '.':
			sounds = false
			continue
		case character == '-' && sounds:
			continue
		case character == '-':
			return fmt.Errorf("%s has a - in step %d, and no note before it to hold", name, i+1)
		case character < '1' || character > '9':
			return fmt.Errorf("%s has the step %q, want 1 to 9, - to hold a note, or a dot", name, character)
		}
		sounds = true
		held := i + 1
		for held < len(line) && line[held] == '-' {
			held++
		}
		for _, bar := range s.Bars {
			start := (bar - 1) * s.BarLength()
			s.notes = append(s.notes, note{
				start: start + s.Swung(i*length, length), end: start + s.Swung(held*length, length),
				step: which, velocity: byte(character-'0') * velocityStep, name: name,
			})
		}
	}
	return nil
}

// bars puts the notes and the eighths of each bar in their order.
func (s *sheet) bars() [][]point {
	const eighth, clockTick = grid.TicksPerQuarterNote / 2, grid.TicksPerQuarterNote / clock.TicksPerQuarterNote
	bars := make([][]point, s.Last)
	for number := range bars {
		at := map[int]*point{}
		place := func(ticks int) *point {
			if at[ticks] == nil {
				at[ticks] = &point{tick: ticks / clockTick, after: int64(ticks%clockTick) << 16 / clockTick}
			}
			return at[ticks]
		}
		for ticks := 0; ticks < s.BarLength(); ticks += eighth {
			place(s.Swung(ticks, eighth)).eighth = true
		}
		start := number * s.BarLength()
		for _, each := range s.notes {
			if each.start < start || each.start >= start+s.BarLength() {
				continue
			}
			here := place(each.start - start)
			here.step, here.velocity, here.leads = each.step, each.velocity, each.leads
			// A note ends a tick before the next one can begin. So its end
			// takes no time on the MIDI cable at the beat.
			here.end = max((each.end-start)/clockTick-1, here.tick+1)
		}
		for _, each := range at {
			bars[number] = append(bars[number], *each)
		}
		slices.SortFunc(bars[number], func(a, b point) int {
			return cmp.Or(cmp.Compare(a.tick, b.tick), cmp.Compare(a.after, b.after))
		})
	}
	return bars
}
