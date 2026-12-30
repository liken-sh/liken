// Package grid reads the lines that every pattern has in common when a person
// writes it as text: the tempo, the meter, the swing, and the bars. A line of
// a drum or of a bass has one character for each step of the bar, and the grid
// says when each step is.
package grid

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// TicksPerQuarterNote is the resolution of every time in a pattern.
const TicksPerQuarterNote = 480

// A Grid is what the lines have said so far.
type Grid struct {
	Tempo       float64 // 0 before its line
	Beats, Unit int
	// Swing is where the second note of each pair of SwingNote ticks is, in
	// percent of the pair.
	Swing     float64
	SwingNote int
	Bars      []int // the bars that the lines are in now
	Last      int   // the highest bar so far
}

// New is a grid in 4/4 that doesn't swing.
func New() Grid {
	return Grid{Beats: 4, Unit: 4, Swing: 50, SwingNote: TicksPerQuarterNote / 2}
}

// Setting returns what reads the rest of a line that begins with the word, or
// nil when the word is no setting of the grid.
func (g *Grid) Setting(word string) func(rest []string) error {
	return map[string]func([]string) error{"tempo": g.setTempo, "meter": g.setMeter, "swing": g.setSwing}[word]
}

func (g *Grid) setTempo(words []string) error {
	tempo, err := strconv.Atoi(strings.Join(words, " "))
	if err != nil || tempo < 20 || tempo > 300 {
		return fmt.Errorf("tempo is %q, want quarter notes in a minute, from 20 to 300", strings.Join(words, " "))
	}
	g.Tempo = float64(tempo)
	return nil
}

func (g *Grid) setMeter(words []string) error {
	text := strings.Join(words, " ")
	beats, unit, _ := strings.Cut(text, "/")
	var err error
	if g.Beats, err = strconv.Atoi(beats); err != nil || g.Beats < 1 || g.Beats > 32 {
		return fmt.Errorf("meter is %q, want one such as 3/4", text)
	}
	if g.Unit, err = strconv.Atoi(unit); err != nil || !slices.Contains([]int{1, 2, 4, 8, 16}, g.Unit) {
		return fmt.Errorf("meter is %q, want one such as 3/4", text)
	}
	return nil
}

func (g *Grid) setSwing(words []string) error {
	text := strings.Join(words, " ")
	if _, err := fmt.Sscanf(text, "%d %f", &g.SwingNote, &g.Swing); err != nil ||
		(g.SwingNote != 8 && g.SwingNote != 16) || g.Swing < 50 || g.Swing > 75 {
		return fmt.Errorf("swing is %q, want 8 or 16 for the notes that swing, and 50 to 75 percent, such as: swing 8 62", text)
	}
	g.SwingNote = 4 * TicksPerQuarterNote / g.SwingNote
	return nil
}

// SetBars reads the numbers after the word bar or bars.
func (g *Grid) SetBars(words []string) error {
	g.Bars = nil
	for _, word := range words {
		bar, err := strconv.Atoi(word)
		if err != nil || bar < 1 || bar > 64 {
			return fmt.Errorf("the bar is %q, want a number from 1 to 64", word)
		}
		g.Bars = append(g.Bars, bar)
		g.Last = max(g.Last, bar)
	}
	if len(g.Bars) == 0 {
		return errors.New("bars has no number")
	}
	return nil
}

// BarLength is the length of one bar, in ticks.
func (g *Grid) BarLength() int { return 4 * TicksPerQuarterNote * g.Beats / g.Unit }

// Step returns the length of one step of a line with that many steps. The name
// is the one of the line, for the error.
func (g *Grid) Step(name string, steps int) (int, error) {
	if len(g.Bars) == 0 {
		return 0, fmt.Errorf("%s comes before the first line with bars", name)
	}
	if g.Tempo == 0 {
		return 0, fmt.Errorf("%s comes before the tempo", name)
	}
	if steps == 0 || g.BarLength()%steps != 0 {
		return 0, fmt.Errorf("%s has %d steps, which don't divide a bar of %d/%d", name, steps, g.Beats, g.Unit)
	}
	return g.BarLength() / steps, nil
}

// Swung moves the notes of a straight line, whose steps halve the note that
// swings, or halve it again. A line of triplets has its own swing, and stays
// as it is.
func (g *Grid) Swung(at, step int) int {
	steps := g.SwingNote / step
	if g.SwingNote%step != 0 || steps&(steps-1) != 0 {
		return at
	}
	pair := 2 * g.SwingNote
	middle := float64(pair) * g.Swing / 100
	in := float64(at % pair)
	if half := float64(g.SwingNote); in <= half {
		in *= middle / half
	} else {
		in = middle + (in-half)*(float64(pair)-middle)/half
	}
	return at/pair*pair + int(math.Round(in))
}
