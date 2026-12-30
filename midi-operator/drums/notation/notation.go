// Package notation reads a drum pattern that a person wrote as text, and
// makes the notes of a MIDI file from it. The README of drums describes the
// text.
package notation

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/midi-operator/drums/midifile"
)

const (
	ticksPerQuarterNote = 480
	drumChannel         = 9 // channel 10, as General MIDI has it

	// velocityStep makes 126 of a 9, and 14 of a 1.
	velocityStep = 14
	// A flam is a soft stroke this long before the loud one.
	flamMilliseconds = 25
	flamVelocity     = 45
	flam             = 'f'
)

// A voice is a drum, by its key in the General MIDI drum map. The length is in
// ticks. It keeps the end of a short note off the next sixteenth, where it
// would take time on the cable from a note that people hear.
type voice struct {
	key    byte
	length int
}

const (
	short = 100 // a little less than a sixteenth
	long  = 460 // a little less than a quarter note
	rings = 940 // a little less than a half note
)

var voices = map[string]voice{
	"kick":        {36, short},
	"rim":         {37, short}, // the stick across the snare
	"snare":       {38, short},
	"clap":        {39, short}, // the hand clap
	"floor-tom":   {41, short},
	"low-tom":     {45, short},
	"mid-tom":     {47, short},
	"high-tom":    {50, short},
	"hat":         {42, short},
	"pedal":       {44, short}, // the hi-hat closed with the foot
	"open":        {46, long},  // the open hi-hat, which hat and pedal end
	"crash":       {49, rings},
	"ride":        {51, rings},
	"bell":        {53, rings}, // the middle of the ride
	"splash":      {55, rings},
	"tambourine":  {54, short},
	"cowbell":     {56, short},
	"high-bongo":  {60, short},
	"low-bongo":   {61, short},
	"mute-conga":  {62, short},
	"open-conga":  {63, short},
	"low-conga":   {64, short},
	"high-timbal": {65, short},
	"low-timbal":  {66, short},
	"shaker":      {70, short}, // maracas, which more kits have
	"guiro":       {73, short},
	"long-guiro":  {74, long},
	"claves":      {75, short},
}

// pattern is what the lines have said so far.
type pattern struct {
	tempo       float64
	beats, unit int
	// swing is where the second note of each pair of swingNote ticks is, in
	// percent of the pair.
	swing     float64
	swingNote int
	shift     map[string]float64 // milliseconds by voice, and early is negative
	bars      []int              // the bars that the grid lines are in now
	last      int
	notes     []midifile.Note
}

// Parse makes the MIDI file. An error names its line.
func Parse(text string) (midifile.File, error) {
	p := pattern{beats: 4, unit: 4, swing: 50, swingNote: ticksPerQuarterNote / 2, shift: map[string]float64{}}
	for number, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		if err := p.read(words[0], words[1:]); err != nil {
			return midifile.File{}, fmt.Errorf("line %d: %w", number+1, err)
		}
	}
	if p.tempo == 0 {
		return midifile.File{}, errors.New("the pattern has no tempo, want a line such as: tempo 104")
	}
	if len(p.notes) == 0 {
		return midifile.File{}, errors.New("the pattern has no notes")
	}
	f := midifile.File{
		TicksPerQuarterNote: ticksPerQuarterNote, QuarterNotesPerMinute: p.tempo,
		Beats: p.beats, Unit: p.unit, Notes: p.notes,
	}
	f.Length = p.last * f.BarLength()
	for i := range f.Notes {
		f.Notes[i].Length = min(f.Notes[i].Length, f.Length-f.Notes[i].Start)
	}
	slices.SortStableFunc(f.Notes, func(a, b midifile.Note) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.Key, b.Key))
	})
	return f, nil
}

func (p *pattern) read(word string, rest []string) error {
	if settings := map[string]func([]string) error{
		"tempo": p.setTempo, "meter": p.setMeter, "swing": p.setSwing,
		"late":  func(rest []string) error { return p.setShift(rest, 1) },
		"early": func(rest []string) error { return p.setShift(rest, -1) },
	}; settings[word] != nil {
		if len(p.notes) > 0 {
			return fmt.Errorf("%s has to come before the first drum", word)
		}
		return settings[word](rest)
	}
	if word == "bar" || word == "bars" {
		return p.setBars(rest)
	}
	drum, ok := voices[word]
	if !ok {
		return fmt.Errorf("there's no drum or setting named %q", word)
	}
	return p.strokes(word, drum, strings.Join(rest, ""))
}

func (p *pattern) setTempo(words []string) error {
	tempo, err := strconv.Atoi(strings.Join(words, " "))
	if err != nil || tempo < 20 || tempo > 300 {
		return fmt.Errorf("tempo is %q, want quarter notes in a minute, from 20 to 300", strings.Join(words, " "))
	}
	p.tempo = float64(tempo)
	return nil
}

func (p *pattern) setMeter(words []string) error {
	text := strings.Join(words, " ")
	beats, unit, _ := strings.Cut(text, "/")
	var err error
	if p.beats, err = strconv.Atoi(beats); err != nil || p.beats < 1 || p.beats > 32 {
		return fmt.Errorf("meter is %q, want one such as 3/4", text)
	}
	if p.unit, err = strconv.Atoi(unit); err != nil || !slices.Contains([]int{1, 2, 4, 8, 16}, p.unit) {
		return fmt.Errorf("meter is %q, want one such as 3/4", text)
	}
	return nil
}

func (p *pattern) setSwing(words []string) error {
	text := strings.Join(words, " ")
	if _, err := fmt.Sscanf(text, "%d %f", &p.swingNote, &p.swing); err != nil ||
		(p.swingNote != 8 && p.swingNote != 16) || p.swing < 50 || p.swing > 75 {
		return fmt.Errorf("swing is %q, want 8 or 16 for the notes that swing, and 50 to 75 percent, such as: swing 8 62", text)
	}
	p.swingNote = 4 * ticksPerQuarterNote / p.swingNote
	return nil
}

func (p *pattern) setShift(words []string, sign float64) error {
	if len(words) == 2 {
		shift, err := strconv.ParseFloat(words[1], 64)
		if _, ok := voices[words[0]]; ok && err == nil && shift >= 0 && shift <= 40 {
			p.shift[words[0]] = sign * shift
			return nil
		}
	}
	return fmt.Errorf("found %q, want a drum and 0 to 40 milliseconds, such as: late snare 8", strings.Join(words, " "))
}

func (p *pattern) setBars(words []string) error {
	p.bars = nil
	for _, word := range words {
		bar, err := strconv.Atoi(word)
		if err != nil || bar < 1 || bar > 64 {
			return fmt.Errorf("the bar is %q, want a number from 1 to 64", word)
		}
		p.bars = append(p.bars, bar)
		p.last = max(p.last, bar)
	}
	if len(p.bars) == 0 {
		return errors.New("bars has no number")
	}
	return nil
}

// strokes adds one line of a drum: one character for each step, all of one
// length, that fill the bar.
func (p *pattern) strokes(name string, drum voice, line string) error {
	if len(p.bars) == 0 {
		return fmt.Errorf("%s comes before the first line with bars", name)
	}
	if p.tempo == 0 {
		return fmt.Errorf("%s comes before the tempo", name)
	}
	bar := 4 * ticksPerQuarterNote * p.beats / p.unit
	if len(line) == 0 || bar%len(line) != 0 {
		return fmt.Errorf("%s has %d steps, which don't divide a bar of %d/%d", name, len(line), p.beats, p.unit)
	}
	step := bar / len(line)
	for i, stroke := range line {
		if stroke == '.' {
			continue
		}
		velocity := 9 * velocityStep
		if stroke >= '1' && stroke <= '9' {
			velocity = int(stroke-'0') * velocityStep
		} else if stroke != flam {
			return fmt.Errorf("%s has the step %q, want 1 to 9, f for a flam, or a dot", name, stroke)
		}
		// An early stroke stays in its bar, because another pattern may play
		// the bar before.
		at := max(p.swung(i*step, step)+p.ticks(p.shift[name]), 0)
		for _, bars := range p.bars {
			start := (bars-1)*bar + at
			if stroke == flam {
				if i == 0 {
					return fmt.Errorf("%s has a flam on the first step, and its soft stroke would be before the bar", name)
				}
				p.notes = append(p.notes, midifile.Note{Start: start - p.ticks(flamMilliseconds), Length: p.ticks(flamMilliseconds) / 2,
					Channel: drumChannel, Key: drum.key, Velocity: flamVelocity})
			}
			p.notes = append(p.notes, midifile.Note{Start: start, Length: drum.length,
				Channel: drumChannel, Key: drum.key, Velocity: byte(velocity)})
		}
	}
	return nil
}

// swung moves the notes of a straight line, whose steps halve the note that
// swings, or halve it again. A line of triplets has its own swing, and stays
// as it is.
func (p *pattern) swung(at, step int) int {
	steps := p.swingNote / step
	if p.swingNote%step != 0 || steps&(steps-1) != 0 {
		return at
	}
	pair := 2 * p.swingNote
	middle := float64(pair) * p.swing / 100
	in := float64(at % pair)
	if half := float64(p.swingNote); in <= half {
		in *= middle / half
	} else {
		in = middle + (in-half)*(float64(pair)-middle)/half
	}
	return at/pair*pair + int(math.Round(in))
}

func (p *pattern) ticks(milliseconds float64) int {
	return int(math.Round(milliseconds * p.tempo * ticksPerQuarterNote / 60_000))
}
