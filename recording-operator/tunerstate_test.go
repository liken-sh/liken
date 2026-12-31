package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The tests of the tuner in recorder/ read these examples too.
func TestTheArgumentsOfATuner(t *testing.T) {
	t.Parallel()
	var example []string
	if err := json.Unmarshal([]byte(readTestdata(t, "tuner-arguments.json")), &example); err != nil {
		t.Fatalf("decoding the example: %v", err)
	}
	want := tunerWish{source: "node-1-usb-mixer", sourceNode: "alsa_input.usb-mixer.pro-input-0", channels: []tunerInput{{4, "trumpet"}, {11, "a=b"}}}
	if got := tunerArguments(want); !reflect.DeepEqual(got, example) {
		t.Errorf("the arguments are %q, want the example %q", got, example)
	}
	if got, err := readTunerArguments(example); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the example became %+v with the error %v, want %+v", got, err, want)
	}
}

func TestArgumentsThatNoTunerHas(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"", "tuner", "chords --source a --source-node b --channel 1=kick", "tuner --source a --channel 1=kick", "tuner --source-node b --channel 1=kick",
		"tuner --source a --source-node b", "tuner --source a --source-node b --channel 0=kick", "tuner --source a --source-node b --channel kick",
		"tuner --source a --source-node b --channel 1=", "tuner --source a --source-node b --channel 1=kick more", "tuner --volume 3",
	} {
		if got, err := readTunerArguments(strings.Fields(bad)); err == nil {
			t.Errorf("the arguments %q became %+v, want an error", bad, got)
		}
	}
}

func TestTheLinesOfATuner(t *testing.T) {
	t.Parallel()
	trumpet, other := tunerInput{4, "trumpet"}, tunerInput{11, "a=b"}
	quiet := []tunedInput{{tunerInput: trumpet}, {tunerInput: other}}
	of := func(state, message string, channels []tunedInput, plays bool) tunerState {
		return tunerState{Source: "node-1-usb-mixer", State: state, Message: message, Channels: channels, Plays: plays}
	}
	want := []tunerState{
		of(tunerStarting, "", quiet, false),
		of(tunerListening, "", quiet, false),
		of(tunerListening, "", []tunedInput{{tunerInput: trumpet, Hertz: 462.84}, {tunerInput: other}}, true),
		of(tunerListening, "", []tunedInput{{tunerInput: trumpet}, {tunerInput: other, Hertz: 65.41, Several: true}}, false),
		of(tunerFailed, "it is away. Turn it on and check its USB cable", quiet, false),
	}
	lines := linesOf(t, "tuner-state.jsonl")
	if len(lines) != len(want) {
		t.Fatalf("there are %d examples, want %d", len(lines), len(want))
	}
	for index, line := range lines {
		got, err := readTunerState([]byte(line))
		if err != nil || !reflect.DeepEqual(got, want[index]) {
			t.Errorf("the line %s became %+v with the error %v, want %+v", line, got, err, want[index])
		}
		if hears := (tunerWish{source: "node-1-usb-mixer", channels: []tunerInput{trumpet, other}}); !got.hears().equal(hears) {
			t.Errorf("the line %s is about %+v, want %+v", line, got.hears(), hears)
		}
	}
}

func TestALineThatNobodyCanDraw(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"", "<!DOCTYPE html>", `{}`, `{"state":"ready"}`, `{"state":"listening","channels":[{"number":1,"name":"kick","hertz":-5}]}`, `{"state":"listening","channels":[{"number":1,"name":"kick","hertz":1e300}]}`} {
		if state, err := readTunerState([]byte(line)); err == nil {
			t.Errorf("the line %q became %+v, want an error", line, state)
		}
	}
}
