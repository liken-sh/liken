package main

// The state of the splitter, a stream of JSON lines like the recorder's.
// splitter/README.md documents it, and splitter/testdata/state.jsonl has
// examples of the lines. The operator reads it for PlayAlongReady and for the
// parts of the model, and studio-control reads it for the screen.

import (
	"encoding/json"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	backingLoading  = "loading"
	backingStarting = "starting"
	backingPlaying  = "playing"
	backingLate     = "late"
	backingFailed   = "failed"
	// backingDirect means that the splitter rests, because people hear the phone
	// itself.
	backingDirect = "direct"
)

// splitterState is one line of the stream.
type splitterState struct {
	State   string `json:"state"`
	Message string `json:"message"`
	// Delay is how many seconds after the backing track the song is heard.
	Delay *float64 `json:"delay"`
	Model string   `json:"model"`
	// Parts has the parts of the model in its order. It is empty when the
	// splitter can't read the model.
	Parts []backingPart `json:"parts"`
	// Backing is the whole song and Heard is what is left of it, both at the
	// time when the sound goes out. In direct, Backing is what arrives from the
	// phone now, and nobody hears it from the splitter.
	Backing sides `json:"song"`
	Heard   sides `json:"heard"`
}

// backingPart is a part of the model. Out means that nobody hears it, which is
// true some time after the Recorder says so.
type backingPart struct {
	recording.PlayAlongPart
	Out bool `json:"out"`
}

// ofModel returns the parts without what changes with a key.
func (s splitterState) ofModel() []recording.PlayAlongPart {
	var parts []recording.PlayAlongPart
	for _, part := range s.Parts {
		parts = append(parts, part.PlayAlongPart)
	}
	return parts
}

// sides has the peaks of a stereo sound in dBFS, and nil for silence.
type sides struct {
	Left  *float64 `json:"left"`
	Right *float64 `json:"right"`
}

func readSplitterState(line []byte) (splitterState, error) {
	var state splitterState
	err := json.Unmarshal(line, &state)
	for index := range state.Parts {
		if key := state.Parts[index].Key; len(key) != 1 || key[0] < 'a' || key[0] > 'z' {
			state.Parts[index].Key = ""
		}
	}
	return state, err
}

// works reports whether the splitter has its model and can split a song.
func (s splitterState) works() bool { return s.State != backingLoading && s.State != backingFailed }

// differs reports whether the operator has to do something about the change.
// Whether the song plays and which parts are out is only for the screen.
func (s splitterState) differs(next splitterState) bool {
	return s.works() != next.works() || !s.works() && (s.State != next.State || s.Message != next.Message) ||
		s.Model != next.Model || !slices.Equal(s.ofModel(), next.ofModel())
}
