package main

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The tests of the program read the same examples.
func TestTheArgumentsOfAChordFile(t *testing.T) {
	t.Parallel()
	wish := chordFileWish{directory: "practice-room/2026-12-21-1915", uid: recordingUID, model: modelPath, inputs: []chordInput{
		{"piano", []string{"piano-left", "piano-right"}}, {"vocal", []string{"vocal"}},
	}}
	if got, want := wish.arguments(), exampleArguments(t, "name-chords-arguments.json"); !slices.Equal(got, want) {
		t.Errorf("the arguments are\n%q\nwant\n%q", got, want)
	}
}

// exampleArguments reads the arguments of a program that recorder/ has as an example.
func exampleArguments(t *testing.T, file string) (arguments []string) {
	t.Helper()
	body, err := os.ReadFile("recorder/testdata/" + file)
	if err == nil {
		err = json.Unmarshal(body, &arguments)
	}
	if err != nil {
		t.Fatalf("reading the example %s: %v", file, err)
	}
	return arguments
}

func TestTheReportOfAChordFile(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile("recorder/testdata/name-chords-report.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	want := []chordReport{
		{Model: "small-1"},
		{Model: "own-1", ModelFailure: "opening model.json: No such file or directory (os error 2)"},
		{Failed: []failedFile{{File: "piano-left.wav", Reason: "Missing", Message: "the archive has no piano-left.wav"}}},
		{Failed: []failedFile{{File: chordFileName, Reason: "CopyFailed", Message: "opening the archive: Permission denied (os error 13)"}}},
	}
	for index, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var got chordReport
		if err := json.Unmarshal([]byte(line), &got); err != nil || !reflect.DeepEqual(got, want[index]) {
			t.Errorf("the report %s is %+v (%v), want %+v", line, got, err, want[index])
		}
	}
}
