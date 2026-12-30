package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/midi-operator/drums/midifile"
)

// A pattern is one MIDI file of the image, cut into bars.
type pattern struct {
	name, style           string
	program               int
	beats, unit           int
	quarterNotesPerMinute int
	bars                  [][]hit
}

// A hit is one note. Its time is a tick of the clock in the bar, and the part
// of the next tick that has to pass after it, in 1/65536.
type hit struct {
	tick, length   int
	after          int64
	note, velocity byte
}

// ticksPerQuarterNote is the rate of a MIDI clock.
const ticksPerQuarterNote = 24

// fileName is the style's directory, the program number, and the name.
var fileName = regexp.MustCompile(`^([a-z0-9]+(?:-[a-z0-9]+)*)/([0-9]{1,3})-([a-z0-9]+(?:-[a-z0-9]+)*)\.mid$`)

// loadPatterns reads every file, in the order of the programs. When it can't
// use some, the error names each of them.
func loadPatterns(directory string) ([]pattern, error) {
	files := os.DirFS(directory)
	var patterns []pattern
	var failed []error
	taken := map[string]string{}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		p, err := loadPattern(files, name)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", name, err))
			return nil
		}
		for _, claim := range []string{fmt.Sprintf("the program %d", p.program), fmt.Sprintf("the name %q", p.name)} {
			if other, ok := taken[claim]; ok {
				failed = append(failed, fmt.Errorf("%s: %s already has %s, choose another", name, other, claim))
			}
			taken[claim] = name
		}
		patterns = append(patterns, p)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the MIDI files in %s: %w", directory, err)
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("the drums can't use these files in %s:\n%w", directory, errors.Join(failed...))
	}
	if len(patterns) == 0 {
		return nil, fmt.Errorf("%s has no MIDI files, want some such as rock/001-straight-eighths.mid", directory)
	}
	slices.SortFunc(patterns, func(a, b pattern) int { return cmp.Compare(a.program, b.program) })
	return patterns, nil
}

func loadPattern(files fs.FS, name string) (pattern, error) {
	parts := fileName.FindStringSubmatch(name)
	if parts == nil {
		return pattern{}, errors.New("the file's name isn't <style>/<program>-<name>.mid in lowercase letters, digits, and hyphens, such as rock/001-straight-eighths.mid")
	}
	program, _ := strconv.Atoi(parts[2])
	if program < 1 || program > 128 {
		return pattern{}, fmt.Errorf("the program is %d, want 1 to 128", program)
	}
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return pattern{}, err
	}
	file, err := midifile.Read(data)
	if err != nil {
		return pattern{}, err
	}
	if len(file.Notes) == 0 {
		return pattern{}, errors.New("the file has no notes")
	}
	if 4*ticksPerQuarterNote*file.Beats%file.Unit != 0 {
		return pattern{}, fmt.Errorf("a MIDI clock can't count a bar of %d/%d", file.Beats, file.Unit)
	}
	p := pattern{
		name: parts[3], style: parts[1], program: program, beats: file.Beats, unit: file.Unit,
		quarterNotesPerMinute: int(math.Round(file.QuarterNotesPerMinute)),
		bars:                  make([][]hit, file.Bars()),
	}
	bar := file.BarLength()
	for _, note := range file.Notes {
		if other := file.Notes[0].Channel; note.Channel != other {
			return pattern{}, fmt.Errorf("the file has notes on channels %d and %d, want only the drums", other+1, note.Channel+1)
		}
		at := note.Start % bar * ticksPerQuarterNote
		number := note.Start / bar
		p.bars[number] = append(p.bars[number], hit{
			tick:   at / file.TicksPerQuarterNote,
			after:  int64(at%file.TicksPerQuarterNote) << 16 / int64(file.TicksPerQuarterNote),
			length: max(note.Length*ticksPerQuarterNote/file.TicksPerQuarterNote, 1),
			note:   note.Key, velocity: note.Velocity,
		})
	}
	for _, hits := range p.bars {
		slices.SortStableFunc(hits, func(a, b hit) int {
			return cmp.Or(cmp.Compare(a.tick, b.tick), cmp.Compare(a.after, b.after), cmp.Compare(rank(a.note), rank(b.note)))
		})
	}
	return p, nil
}

// rank puts the notes of one beat in the order in which people hear a late
// one. Each note takes time on a MIDI cable, so the last ones sound a few
// milliseconds after the first.
func rank(note byte) int {
	switch note {
	case 35, 36: // kicks
		return 0
	case 37, 38, 39, 40: // rim, snares, and hand clap
		return 1
	case 42, 44, 46: // hi-hats
		return 3
	case 49, 51, 52, 53, 55, 57, 59: // crashes, rides, and splash
		return 4
	}
	return 2 // toms and percussion
}

// describe writes the list that the operator shows in status.patterns.
func describe(patterns []pattern) string {
	var list strings.Builder
	list.WriteString("patterns:\n")
	for _, p := range patterns {
		// The names have only letters, digits, and hyphens, and quotes keep
		// one such as 1-2 or no a string.
		fmt.Fprintf(&list, "  - { name: %q, style: %q, program: %d, beats: %d, unit: %d, quarterNotesPerMinute: %d }\n",
			p.name, p.style, p.program, p.beats, p.unit, p.quarterNotesPerMinute)
	}
	return list.String()
}
