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
	"errors"
	"fmt"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// tunerInput is a channel of a Source. Its number counts from 1.
type tunerInput struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// tunerWish is the sound that a tuner hears. The channels are all of one
// Source.
type tunerWish struct {
	source   string
	channels []tunerInput
	// model is the directory with a net for the chord finder. A tuner has none.
	model string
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

// tunedChannels returns the channels of a session that can have a pitch, or
// an error for a Recorder or a Studio that no session can start with. The
// returns of an instrument are left out, because a synthesizer has a tuning of
// its own, and so are the channels of a backing track, because nobody tunes to
// a finished song. A session records one interface, so all of them are on one.
func tunedChannels(from *studio.Studio, r *recording.Recorder) ([]studio.WiredChannel, error) {
	wiring, err := studio.Resolve(from.Spec)
	if err != nil {
		return nil, err
	}
	channels, err := wiring.Select(r.Spec.Channels.Include, r.Spec.Channels.Exclude)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(channels, func(w studio.WiredChannel) bool { return w.Source != channels[0].Source }) {
		return nil, errors.New("the channels are on several interfaces")
	}
	backing := from.Spec.BackingChannelNames()
	channels = slices.DeleteFunc(channels, func(w studio.WiredChannel) bool { return slices.Contains(backing, w.Name) })
	for _, instrument := range from.Spec.Instruments {
		for _, name := range instrument.Returns {
			// A wrong name is a fault of the Studio, and takes nothing away.
			returns, _ := wiring.Select([]string{name}, nil)
			channels = slices.DeleteFunc(channels, func(w studio.WiredChannel) bool { return slices.Contains(returns, w) })
		}
	}
	return channels, nil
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
