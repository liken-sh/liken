package main

// What passes between the tuner and control: the sound that the tuner hears,
// and its state as a stream of JSON lines, GET /state. Both programs are this
// one, so this file is the contract. A line looks like this:
//
//	{"source":"node-1-usb-mixer","state":"listening","channels":[{"number":4,"name":"trumpet","hertz":462.84}],"plays":true}
//
// The tuner sends a line every 50 ms while a channel has a pitch, also when it
// stays the same, because control drops a pitch that is older than pitchContact.
// It sends one at once for another state, and otherwise each second.
//
// A line has no time in it, because the tuner can be on a machine whose clock
// differs. Each one is about the moment in which it was sent, so control counts
// from its arrival, and a tuner that hears nothing new repeats no old pitch.

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// tunerInput is a channel of a Source. Its number counts from 1.
type tunerInput struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// tunerWish is the sound that a tuner or a chord finder hears. The channels are all of one
// Source. A tuner has the channels, and a chord finder the inputs.
type tunerWish struct {
	source   string
	channels []tunerInput
	inputs   []chordsInput
	// model is the directory with a net for the chord finder. A tuner has none.
	model string
	// outbox is where a chord finder has the outbox, and mount is what the operator mounts there.
	// Both are empty without spec.layers.
	outbox string
	mount  outboxMount
}

// chordsInput is what a chord finder hears as one sound.
type chordsInput struct {
	name    string
	numbers []int
	// splits means that people hear it when it comes out of the splitter.
	splits bool
}

func (w tunerWish) empty() bool { return len(w.channels) == 0 && len(w.inputs) == 0 }

// heard returns every channel, with the name that a message about it has.
func (w tunerWish) heard() []tunerInput {
	heard := slices.Clone(w.channels)
	for _, input := range w.inputs {
		for _, number := range input.numbers {
			heard = append(heard, tunerInput{number, input.name})
		}
	}
	return heard
}

func (w tunerWish) equal(other tunerWish) bool {
	return w.source == other.source && slices.Equal(w.channels, other.channels)
}

func newTunerWish(source string, channels []studio.WiredChannel) tunerWish {
	wish := tunerWish{source: source}
	for _, each := range channels {
		wish.channels = append(wish.channels, tunerInput{each.Number, each.Name})
	}
	return wish
}

// The states of a tuner.
const (
	tunerStarting  = "starting"
	tunerListening = "listening"
	tunerFailed    = "failed"
)

// tunerState is one line of the stream.
type tunerState struct {
	Source string `json:"source"`
	State  string `json:"state"`
	// Message is why the tuner failed, such as "audio-api doesn't answer". On the
	// screen, "The tuner can't hear the mixer, because" comes before it.
	Message string `json:"message,omitempty"`
	// Channels has every channel that the tuner hears.
	Channels []tunedInput `json:"channels"`
	// Plays means that somebody holds a note now.
	Plays bool `json:"plays,omitempty"`
}

// tunedInput is a channel with its pitch, which is absent while it has none.
type tunedInput struct {
	tunerInput
	Hertz float64 `json:"hertz,omitempty"`
	// Several means that this is the common pitch of some strings, below all of them, and
	// no note that somebody plays.
	Several bool `json:"several,omitempty"`
}

// readTunerState refuses a line that control couldn't draw. The logarithm of a
// negative pitch isn't a number, and JSON has no word for that.
func readTunerState(line []byte) (tunerState, error) {
	var state tunerState
	if err := json.Unmarshal(line, &state); err != nil {
		return tunerState{}, err
	}
	if state.State != tunerStarting && state.State != tunerListening && state.State != tunerFailed {
		return tunerState{}, fmt.Errorf("the tuner has the state %q, want %s, %s, or %s", state.State, tunerStarting, tunerListening, tunerFailed)
	}
	for _, each := range state.Channels {
		if each.Hertz < 0 || each.Hertz > pitchRate {
			return tunerState{}, fmt.Errorf("the channel %s has a pitch of %g Hz, want 0 to %d", each.Name, each.Hertz, pitchRate)
		}
	}
	return state, nil
}

// hears returns what the line is about.
func (s tunerState) hears() tunerWish {
	wish := tunerWish{source: s.Source}
	for _, each := range s.Channels {
		wish.channels = append(wish.channels, each.tunerInput)
	}
	return wish
}
