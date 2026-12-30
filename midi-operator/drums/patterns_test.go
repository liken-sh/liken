package main

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/drums/midifile"
	"github.com/liken-sh/liken/midi-operator/drums/notation"
)

// ourFiles makes the MIDI files of the image, by their name.
func ourFiles(t *testing.T) (directory string, files map[string]midifile.File) {
	t.Helper()
	paths, err := filepath.Glob("patterns/*/*.txt")
	if err != nil || len(paths) == 0 {
		t.Fatalf("found %d patterns: %v", len(paths), err)
	}
	directory, files = t.TempDir(), map[string]midifile.File{}
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := notation.Parse(string(text))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path, "patterns/"), ".txt") + ".mid"
		writeFile(t, filepath.Join(directory, name), file.Bytes())
		files[name] = file
	}
	return directory, files
}

func fileOf(p pattern) string { return fmt.Sprintf("%s/%03d-%s.mid", p.style, p.program, p.name) }

// TestEachPatternPlaysTheNotesOfItsFile plays every pattern twice, at its own
// tempo, after a count-in.
func TestEachPatternPlaysTheNotesOfItsFile(t *testing.T) {
	directory, files := ourFiles(t)
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range patterns {
		t.Run(p.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				file := files[fileOf(p)]
				r := newRoom(t, []pattern{p})
				r.interval = time.Minute / time.Duration(24*p.quarterNotesPerMinute)
				ticksInBar := 96 * p.beats / p.unit
				for bar := range 2*len(p.bars) + 1 {
					r.bar(bar, p.beats, byte(p.unit))
					r.ticks(ticksInBar)
				}
				r.close()
				wantList(t, "strokes", heard(r), written(file, r.interval, ticksInBar)...)
			})
		})
	}
}

// heard and written list the notes to a tenth of a millisecond.
func heard(r *room) []string {
	var notes []message
	for _, m := range r.messages() {
		if m.velocity > 0 {
			notes = append(notes, m)
		}
	}
	return stroke(notes)
}

func written(file midifile.File, interval time.Duration, ticksInBar int) []string {
	var notes []message
	for round := range 2 {
		for _, note := range file.Notes {
			ticks := float64(ticksInBar) + float64(round*file.Length+note.Start)*24/float64(file.TicksPerQuarterNote)
			notes = append(notes, message{time.Duration(math.Round(ticks * float64(interval))), note.Key, note.Velocity})
		}
	}
	return stroke(notes)
}

func stroke(notes []message) []string {
	const precision = 100 * time.Microsecond
	for i := range notes {
		notes[i].at = (notes[i].at + precision/4).Truncate(precision)
	}
	slices.SortFunc(notes, func(a, b message) int { return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.note, b.note)) })
	var list []string
	for _, m := range notes {
		list = append(list, fmt.Sprintf("%v note %d at %d", m.at, m.note, m.velocity))
	}
	return list
}

func TestEachStyleHasItsNumbers(t *testing.T) {
	directory, _ := ourFiles(t)
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	// Twelve for each style, and 97 to 128 for the files that people add.
	first := map[string]int{"rock": 1, "blues": 13, "funk": 25, "soul": 37, "jazz": 49, "country-folk": 61, "ballad": 73, "latin": 85}
	for _, p := range patterns {
		if number, ok := first[p.style]; !ok || p.program < number || p.program >= number+12 {
			t.Errorf("%s/%s has the program %d, and the style begins at %d", p.style, p.name, p.program, number)
		}
	}
}

func TestEachPatternIsAPatternOfItsOwn(t *testing.T) {
	directory, _ := ourFiles(t)
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range patterns {
		if len(p.bars) != 2 && len(p.bars) != 4 {
			t.Errorf("%s has %d bars, want 2 or 4", p.name, len(p.bars))
		}
		for number, bar := range p.bars {
			if len(bar) < 4 {
				t.Errorf("bar %d of %s has %d notes", number+1, p.name, len(bar))
			}
		}
		for _, other := range patterns[i+1:] {
			if share := inCommon(p, other); other.style == p.style && share > 0.6 {
				t.Errorf("%s and %s have %.0f%% of their notes in common", p.name, other.name, 100*share)
			}
		}
	}
}

// TestAnOpenHiHatIsClosedAgain checks that a pattern leaves no open hi-hat to
// ring over the beats after it. The closed one or the pedal ends it, because
// they are the same cymbals.
func TestAnOpenHiHatIsClosedAgain(t *testing.T) {
	const closed, pedal, open = 42, 44, 46
	_, files := ourFiles(t)
	for name, file := range files {
		for i, note := range file.Notes {
			if note.Key != open {
				continue
			}
			next := file.Length // The pattern begins again there.
			var here []byte
			for _, other := range append(file.Notes[i+1:], file.Notes...) {
				if other.Key == closed || other.Key == pedal {
					next = other.Start
					break
				}
			}
			for _, other := range file.Notes {
				if other.Start == note.Start {
					here = append(here, other.Key)
				}
			}
			if wait := (next - note.Start + file.Length) % file.Length; wait == 0 || wait > 2*file.TicksPerQuarterNote {
				t.Errorf("%s opens the hi-hat at %d, and closes it %d ticks later", name, note.Start, wait)
			}
			if slices.Contains(here, closed) || slices.Contains(here, pedal) {
				t.Errorf("%s opens and closes the hi-hat at %d", name, note.Start)
			}
		}
	}
}

// inCommon is the share of the notes that both patterns have at the same
// sixteenth of four bars, of all that either one has.
func inCommon(a, b pattern) float64 {
	type place struct {
		bar, sixteenth int
		note           byte
	}
	places := func(p pattern) map[place]bool {
		set := map[place]bool{}
		for bar := range 4 {
			for _, h := range p.bars[bar%len(p.bars)] {
				set[place{bar, (h.tick + 2) / 6, h.note}] = true
			}
		}
		return set
	}
	first, second := places(a), places(b)
	both := 0
	for place := range first {
		if second[place] {
			both++
		}
	}
	return float64(both) / float64(len(first)+len(second)-both)
}
