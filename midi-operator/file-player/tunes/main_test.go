package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

func TestTheTunesFillTheirBars(t *testing.T) {
	directory := t.TempDir()
	if err := write(directory); err != nil {
		t.Fatal(err)
	}
	for file, bars := range map[string]int{"classical/ode-to-joy.mid": 16, "classical/minuet-in-g.mid": 8} {
		data, err := os.ReadFile(filepath.Join(directory, file))
		if err != nil {
			t.Fatal(err)
		}
		read, err := midifile.Read(data)
		if err != nil || read.Bars() != bars || read.Length != bars*read.BarLength() {
			t.Errorf("%s has %d bars and %d ticks, %v, want %d whole bars", file, read.Bars(), read.Length, err, bars)
		}
	}
}

func TestAWordThatIsNoNote(t *testing.T) {
	for name, parts := range map[string][]string{
		"no length": {"C4"}, "no octave": {"C:1"}, "no note": {"H4:1"}, "nothing": {":1"}, "two ends": {"C4:1", "C4:2"},
	} {
		if _, err := (tune{beats: 4, parts: parts}).midi(); err == nil {
			t.Errorf("%s: %q became a tune", name, parts)
		}
	}
}

func TestADirectoryThatNobodyCanMake(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := write(file); err == nil {
		t.Error("the tunes were written below a file")
	}
}
