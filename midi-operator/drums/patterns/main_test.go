package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/midi-operator/drums/midifile"
)

func TestConvertWritesAFileForEachPattern(t *testing.T) {
	to := t.TempDir()
	if err := convert(".", to); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(to, "rock/008-rock-in-three.mid"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := midifile.Read(data)
	if err != nil || file.Beats != 3 || file.Unit != 4 || file.QuarterNotesPerMinute != 120 || file.Bars() != 4 {
		t.Errorf("the file has the meter %d/%d, the tempo %v, and %d bars, %v", file.Beats, file.Unit, file.QuarterNotesPerMinute, file.Bars(), err)
	}
}

func TestConvertNamesEveryMistake(t *testing.T) {
	from := t.TempDir()
	if err := os.Mkdir(filepath.Join(from, "rock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := convert(from, t.TempDir()); err == nil || !strings.Contains(err.Error(), "has no patterns") {
		t.Errorf("without files, the error is %v", err)
	}
	for name, text := range map[string]string{"101-a.txt": "tempo x", "102-b.txt": "drum 9..."} {
		if err := os.WriteFile(filepath.Join(from, "rock", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	err := convert(from, t.TempDir())
	for _, want := range []string{`rock/101-a.txt: line 1: tempo is "x"`, `rock/102-b.txt: line 1: there's no drum`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %v, want %s", err, want)
		}
	}
}
