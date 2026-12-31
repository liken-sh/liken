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
