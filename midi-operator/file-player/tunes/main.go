// This program makes the tunes of the image, so that it plays something without
// any files. Both are older than any copyright. The build of the image runs it:
//
//	go run ./file-player/tunes <directory>
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

const ticksPerQuarterNote = 480

// A tune has a part for each channel. A note is its name, its octave, and how many
// quarter notes it's long.
type tune struct {
	file                  string
	quarterNotesPerMinute float64
	beats                 int
	parts                 []string
}

var tunes = []tune{
	// The last movement of the ninth symphony of Ludwig van Beethoven, 1824.
	{"classical/ode-to-joy.mid", 108, 4, []string{
		`E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  E4:1.5 D4:.5 D4:2
		 E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  D4:1.5 C4:.5 C4:2
		 D4:1 D4:1 E4:1 C4:1  D4:1 E4:.5 F4:.5 E4:1 C4:1  D4:1 E4:.5 F4:.5 E4:1 D4:1  C4:1 D4:1 G3:2
		 E4:1 E4:1 F4:1 G4:1  G4:1 F4:1 E4:1 D4:1  C4:1 C4:1 D4:1 E4:1  D4:1.5 C4:.5 C4:2`,
		`C3:4 G2:4 A2:4 G2:4  C3:4 G2:4 A2:4 G2:2 C3:2
		 G2:4 G2:2 C3:2 G2:2 E3:2 A2:2 G2:2  C3:4 G2:4 A2:4 G2:2 C3:2`,
	}},
	// The minuet in G of Christian Petzold, before 1725.
	{"classical/minuet-in-g.mid", 120, 3, []string{
		`D5:1 G4:.5 A4:.5 B4:.5 C5:.5  D5:1 G4:1 G4:1  E5:1 C5:.5 D5:.5 E5:.5 F#5:.5  G5:1 G4:1 G4:1
		 C5:1 D5:.5 C5:.5 B4:.5 A4:.5  B4:1 C5:.5 B4:.5 A4:.5 G4:.5  F#4:1 G4:.5 A4:.5 B4:.5 G4:.5  A4:3`,
		`G3:2 A3:1  B3:3  C4:3  B3:3  A3:3  G3:3  D4:1 B3:1 G3:1  D4:1 D3:.5 C4:.5 B3:.5 A3:.5`,
	}},
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: tunes <directory>")
		os.Exit(2)
	}
	if err := write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "tunes:", err)
		os.Exit(1)
	}
}

func write(directory string) error {
	for _, each := range tunes {
		file, err := each.midi()
		if err != nil {
			return fmt.Errorf("%s: %w", each.file, err)
		}
		target := filepath.Join(directory, each.file)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, file.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (t tune) midi() (midifile.File, error) {
	file := midifile.File{TicksPerQuarterNote: ticksPerQuarterNote, QuarterNotesPerMinute: t.quarterNotesPerMinute, Beats: t.beats, Unit: 4}
	for channel, part := range t.parts {
		at := 0
		for _, word := range strings.Fields(part) {
			name, length, _ := strings.Cut(word, ":")
			key, known := keyOf(name)
			quarters, err := strconv.ParseFloat(length, 64)
			if err != nil || !known {
				return file, fmt.Errorf("%q isn't a note, want one such as F#4:1.5", word)
			}
			ticks := int(quarters * ticksPerQuarterNote)
			velocity := byte(76)
			if at%(t.beats*ticksPerQuarterNote) == 0 {
				velocity = 92
			}
			// A short rest keeps two notes of one key apart.
			file.Notes = append(file.Notes, midifile.Note{Start: at, Length: ticks * 7 / 8, Channel: byte(channel), Key: key, Velocity: velocity})
			at += ticks
		}
		if channel > 0 && at != file.Length {
			return file, fmt.Errorf("the parts end at %d and %d ticks, want one end", file.Length, at)
		}
		file.Length = at
	}
	return file, nil
}

// keyOf reads a name such as F#4. C4 is the middle one, 60.
func keyOf(name string) (byte, bool) {
	steps := map[string]int{"C": 0, "D": 2, "E": 4, "F": 5, "F#": 6, "G": 7, "A": 9, "B": 11}
	if len(name) < 2 {
		return 0, false
	}
	step, known := steps[name[:len(name)-1]]
	octave := int(name[len(name)-1] - '0')
	return byte(12*(octave+1) + step), known && octave >= 0 && octave <= 8
}
