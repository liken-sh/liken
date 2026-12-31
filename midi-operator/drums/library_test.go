package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

// aFile is a file that the drums can play. A case changes one thing in it.
func aFile() midifile.File {
	return midifile.File{
		TicksPerQuarterNote: 96, QuarterNotesPerMinute: 90.4, Beats: 4, Unit: 4, Length: 384,
		Notes: []midifile.Note{{Start: 0, Length: 0, Channel: 9, Key: 36, Velocity: 100}},
	}
}

func TestLoadPatterns(t *testing.T) {
	directory := t.TempDir()
	file := aFile()
	// The end of the last note is a little after the bar.
	file.Notes = append(file.Notes, midifile.Note{Start: 380, Length: 50, Channel: 9, Key: 49, Velocity: 90})
	file.Length = 430
	writeFile(t, filepath.Join(directory, "metal/101-double-kick.mid"), file.Bytes())
	writeFile(t, filepath.Join(directory, "rock/1-first.mid"), file.Bytes())
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	want := `patterns:
  - { name: "first", style: "rock", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 90 }
  - { name: "double-kick", style: "metal", program: 101, beats: 4, unit: 4, quarterNotesPerMinute: 90 }
`
	if got := describe(patterns); got != want {
		t.Errorf("the list is\n%s\nwant\n%s", got, want)
	}
	if len(patterns[1].bars) != 1 {
		t.Errorf("the pattern has %d bars, want 1", len(patterns[1].bars))
	}
	hits := []hit{{tick: 0, length: 1, note: 36, velocity: 100}, {tick: 95, length: 12, note: 49, velocity: 90}}
	if got := patterns[1].bars[0]; !slices.Equal(got, hits) {
		t.Errorf("the bar has %v, want %v", got, hits)
	}
}

func TestAFileThatTheDrumsCannotPlay(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		change func(*midifile.File)
		want   string
	}{
		{"the name", "rock/groove.mid", nil, "rock/groove.mid: the file's name isn't <style>/<program>-<name>.mid"},
		{"no style", "101-groove.mid", nil, "101-groove.mid: the file's name isn't"},
		{"another kind of file", "rock/readme.txt", nil, "rock/readme.txt: the file's name isn't"},
		{"program 0", "rock/000-groove.mid", nil, "the program is 0, want 1 to 128"},
		{"a high program", "rock/129-groove.mid", nil, "the program is 129, want 1 to 128"},
		{"the same program", "blues/100-groove.mid", nil, "rock/100-taken.mid: blues/100-groove.mid already has the program 100, choose another"},
		{"the same name", "blues/101-taken.mid", nil, `rock/100-taken.mid: blues/101-taken.mid already has the name "taken", choose another`},
		{"no notes", "rock/101-groove.mid", func(f *midifile.File) { f.Notes = nil }, "rock/101-groove.mid: the file has no notes"},
		{"a bass", "rock/101-groove.mid", func(f *midifile.File) {
			f.Notes = append(f.Notes, midifile.Note{Start: 10, Length: 10, Channel: 1, Key: 40, Velocity: 90})
		}, "the file has notes on channels 10 and 2, want only the drums"},
		{"a meter that the clock can't count", "rock/101-groove.mid", func(f *midifile.File) {
			f.Beats, f.Unit, f.TicksPerQuarterNote = 3, 64, 480
		}, "a MIDI clock can't count a bar of 3/64"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory, file := t.TempDir(), aFile()
			writeFile(t, filepath.Join(directory, "rock/100-taken.mid"), file.Bytes())
			if c.change != nil {
				c.change(&file)
			}
			writeFile(t, filepath.Join(directory, c.file), file.Bytes())
			_, err := loadPatterns(directory)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v\nwant %s", err, c.want)
			}
		})
	}
}

func TestEveryBadFileIsNamed(t *testing.T) {
	directory := t.TempDir()
	writeFile(t, filepath.Join(directory, "rock/101-song.mid"), []byte("an MP3"))
	writeFile(t, filepath.Join(directory, "rock/102-empty.mid"), nil)
	_, err := loadPatterns(directory)
	want := "the drums can't use these files in " + directory + ":\n" +
		"rock/101-song.mid: this isn't a Standard MIDI File\n" +
		"rock/102-empty.mid: this isn't a Standard MIDI File"
	if err == nil || err.Error() != want {
		t.Errorf("the error is %v\nwant %s", err, want)
	}
}

func TestNoFiles(t *testing.T) {
	empty := t.TempDir()
	for directory, want := range map[string]string{
		empty:                         " has no MIDI files, want some such as rock/001-straight-eighths.mid",
		filepath.Join(empty, "other"): "no such file or directory",
	} {
		if _, err := loadPatterns(directory); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %v, want %s", err, want)
		}
	}
}

// A file from anywhere can have a byte over 127 where a note should be.
func TestAKeyThatIsNoKeyIsRefused(t *testing.T) {
	directory, file := t.TempDir(), aFile()
	data := bytes.Replace(file.Bytes(), []byte{0x99, 36, 100}, []byte{0x99, 200, 100}, 1)
	writeFile(t, filepath.Join(directory, "rock/101-groove.mid"), data)
	if _, err := loadPatterns(directory); err == nil || !strings.Contains(err.Error(), "has a byte over 127") {
		t.Errorf("the error is %v, want one about the byte", err)
	}
}
