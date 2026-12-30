package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPatterns(t *testing.T) {
	patterns := library(t, map[string]string{
		"metal/101-gallop": "tempo 160\nlike halves\n",
		"rock/1-halves":    halves,
		"jazz/049-waltz":   "tempo 150\nmeter 3/4\nbars 1 2\nroot 8--\n",
	})
	want := `patterns:
  - { name: "halves", style: "rock", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }
  - { name: "waltz", style: "jazz", program: 49, beats: 3, unit: 4, quarterNotesPerMinute: 150 }
  - { name: "gallop", style: "metal", program: 101, beats: 4, unit: 4, quarterNotesPerMinute: 160 }
`
	if got := describe(patterns); got != want {
		t.Errorf("the list is\n%s\nwant\n%s", got, want)
	}
	if len(patterns[1].bars) != 2 {
		t.Errorf("the pattern has %d bars, want 2", len(patterns[1].bars))
	}
}

func TestAFileThatTheBassCannotPlay(t *testing.T) {
	cases := []struct{ name, file, text, want string }{
		{"the name", "rock/groove.txt", halves, "rock/groove.txt: the file's name isn't <style>/<program>-<name>.txt"},
		{"another kind of file", "rock/101-groove.mid", "MThd", "rock/101-groove.mid: the file's name isn't"},
		{"program 0", "rock/000-groove.txt", halves, "the program is 0, want 1 to 128"},
		{"a high program", "rock/129-groove.txt", halves, "the program is 129, want 1 to 128"},
		{"the same program", "blues/100-groove.txt", halves, "rock/100-taken.txt: blues/100-groove.txt already has the program 100, choose another"},
		{"the same name", "blues/101-taken.txt", halves, `rock/100-taken.txt: blues/101-taken.txt already has the name "taken", choose another`},
		{"a mistake", "rock/101-groove.txt", "tempo 0", `rock/101-groove.txt: line 1: tempo is "0"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := t.TempDir()
			writeFile(t, filepath.Join(directory, "rock/100-taken.txt"), halves)
			writeFile(t, filepath.Join(directory, c.file), c.text)
			_, err := loadPatterns(directory)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v\nwant %s", err, c.want)
			}
		})
	}
}

func TestNoFiles(t *testing.T) {
	empty := t.TempDir()
	for directory, want := range map[string]string{
		empty:                         " has no patterns, want some such as rock/001-straight-eighths.txt",
		filepath.Join(empty, "other"): "no such file or directory",
	} {
		if _, err := loadPatterns(directory); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %v, want %s", err, want)
		}
	}
}
