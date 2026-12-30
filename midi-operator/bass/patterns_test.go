package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
	"github.com/liken-sh/liken/midi-operator/drums/notation"
	"github.com/liken-sh/liken/midi-operator/grid"
)

func ourPatterns(t *testing.T) []pattern {
	t.Helper()
	patterns, err := loadPatterns("patterns")
	if err != nil {
		t.Fatal(err)
	}
	return patterns
}

// A stage hears the bass without a pipe, so that a test can play every pattern
// under every chord.
type stage struct {
	t      *testing.T
	name   string
	sounds map[byte]bool
	begun  int
	last   byte // the newest note
}

func (s *stage) SetWriteDeadline(time.Time) error { return nil }

func (s *stage) Write(data []byte) (int, error) {
	for at := 0; at < len(data); at += 3 {
		key := data[at+1]
		if data[at]&0xF0 == 0xB0 { // All Notes Off
			if len(s.sounds) > 0 {
				s.t.Fatalf("%s cuts the notes %v", s.name, s.sounds)
			}
			continue
		}
		if data[at]&0xF0 == 0x80 {
			if !s.sounds[key] {
				s.t.Fatalf("%s ends %d, which doesn't sound", s.name, key)
			}
			delete(s.sounds, key)
			continue
		}
		s.sounds[key], s.last = true, key
		s.begun++
		if key < lowest || key > highest {
			s.t.Errorf("%s plays %d, want %d to %d", s.name, key, lowest, highest)
		}
		if len(s.sounds) > 1 {
			s.t.Fatalf("%s plays the notes %v at once", s.name, s.sounds)
		}
	}
	return len(data), nil
}

// TestEachPatternUnderEveryChord changes the chord in the middle of each beat
// of the pattern, on each root in turn.
func TestEachPatternUnderEveryChord(t *testing.T) {
	kinds := [][]byte{{0, 4, 7}, {0, 3, 7}, {0, 3, 6}, {0, 4, 8}, {0, 2, 7}, {0, 5, 7}, {0, 4, 7, 10}, {0, 4, 7, 11}, {0, 3, 7, 10}, {0, 3, 6, 9}, {0, 4, 7, 9}}
	for _, p := range ourPatterns(t) {
		t.Run(p.name, func(t *testing.T) {
			out := &stage{t: t, name: p.name, sounds: map[byte]bool{}}
			player := newPlayer(out, 2, []pattern{p}, nil, 0)
			now := time.Now()
			player.Receive(now, 0xF0)
			for _, b := range []byte{0x7F, 0x7F, 3, 2, 4, byte(p.beats), map[int]byte{4: 2, 8: 3}[p.unit], 24, 8, 0xF7, 0xFA} {
				player.Receive(now, b)
			}
			played := 0
			for _, kind := range kinds {
				for on := range byte(12) {
					for range 12 * 5 { // Two and a half beats, so each chord begins at another place.
						if played%60 == 3 {
							var keys []byte
							for _, interval := range kind {
								keys = append(keys, 60+on+interval)
							}
							for _, b := range append(messages(0x90, 90, keys), messages(0x80, 0, keys)...) {
								player.hand.receive(now, b)
							}
						}
						played++
						now = now.Add(20 * time.Millisecond)
						player.Receive(now, 0xF8)
					}
				}
			}
			player.Receive(now, 0xFC)
			if len(out.sounds) != 0 {
				t.Errorf("the notes %v are still on", out.sounds)
			}
			if out.begun < len(kinds)*12/2 {
				t.Errorf("the bass began %d notes", out.begun)
			}
		})
	}
}

// swingOf is the line that says how a pattern swings, or the one that a line of
// triplets means.
func swingOf(text string) string {
	triplets := false
	for _, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		if strings.HasPrefix(line, "swing ") {
			return strings.TrimSpace(line)
		}
		if words := strings.Fields(line); len(words) > 1 && words[0] != "like" && !strings.Contains(text, "/8") {
			steps := len(strings.Join(words[1:], ""))
			triplets = triplets || steps == 12 && !strings.Contains(text, "3/4") || steps == 9
		}
	}
	if triplets {
		return "swing 8 66.67"
	}
	return ""
}

// TestTheBassAndTheDrumsHaveTheSamePatterns compares the files, so that one
// name on both is a rhythm section.
func TestTheBassAndTheDrumsHaveTheSamePatterns(t *testing.T) {
	texts := func(directory string) map[string]string {
		paths, err := filepath.Glob(filepath.Join(directory, "*", "*.txt"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("%s has %d patterns: %v", directory, len(paths), err)
		}
		found := map[string]string{}
		for _, path := range paths {
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			found[strings.TrimPrefix(path, directory+"/")] = string(text)
		}
		return found
	}
	drums, bass := texts("../drums/patterns"), texts("patterns")
	if len(drums) != len(bass) {
		t.Errorf("the drums have %d patterns and the bass has %d", len(drums), len(bass))
	}
	for _, p := range ourPatterns(t) {
		name := fmt.Sprintf("%s/%03d-%s.txt", p.style, p.program, p.name)
		file, err := notation.Parse(drums[name])
		if err != nil {
			t.Errorf("the drums have no %s: %v", name, err)
			continue
		}
		if file.Beats != p.beats || file.Unit != p.unit || file.QuarterNotesPerMinute != float64(p.quarterNotesPerMinute) {
			t.Errorf("%s is in %d/%d at %d, and the drums are in %d/%d at %v", name, p.beats, p.unit, p.quarterNotesPerMinute, file.Beats, file.Unit, file.QuarterNotesPerMinute)
		}
		if got, want := swingOf(bass[name]), swingOf(drums[name]); got != want {
			t.Errorf("%s has %q, and the drums have %q", name, got, want)
		}
	}
}

// These five have a kick with a rhythm of its own, and the bass belongs there.
// The test leaves out the other patterns, because a bass isn't wrong when it's
// off the kick: a walking bass has a note on each beat, punk rock has eighths,
// and a son clave has no kick.
func TestTheBassMeetsTheKick(t *testing.T) {
	const tickOfTheDrums = grid.TicksPerQuarterNote / clock.TicksPerQuarterNote
	for _, name := range []string{"boogaloo", "linear-funk", "cowbell-funk", "tom-groove", "swung-funk"} {
		t.Run(name, func(t *testing.T) {
			all := ourPatterns(t)
			p := all[slices.IndexFunc(all, func(p pattern) bool { return p.name == name })]
			text, err := os.ReadFile(fmt.Sprintf("../drums/patterns/%s/%03d-%s.txt", p.style, p.program, p.name))
			if err != nil {
				t.Fatal(err)
			}
			drums, err := notation.Parse(string(text))
			if err != nil {
				t.Fatal(err)
			}
			kicks := map[int]bool{}
			for _, note := range drums.Notes {
				if note.Key == 36 {
					kicks[note.Start/tickOfTheDrums] = true
				}
			}
			on, off := 0, 0
			for bar := range drums.Bars() {
				for _, each := range p.bars[bar%len(p.bars)] {
					switch {
					case each.step == noStep:
					case kicks[bar*96*p.beats/p.unit+each.tick]:
						on++
					default:
						off++
					}
				}
			}
			if on <= off {
				t.Errorf("%d notes are on the kick and %d are off it", on, off)
			}
		})
	}
}
