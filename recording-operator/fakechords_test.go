package main

// The chord finder that answers in a test. The program is a command of the recorder's image, in
// recorder/, and this has only its answers. It hears a sound of tones_test.go, which says its own
// chord, and it is sure of the chord a while after the strum.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// chordIsSure is about how long a chord sounds before the finder is sure of it.
	chordIsSure = 700 * time.Millisecond

	// chordLook is how often the finder looks for something new to say.
	chordLook = time.Second / 20
)

// modelsInTest has what the finder says about the model of an image.
var modelsInTest = map[string]chordsModel{
	"":               {Name: "own-1"},
	chordsModelImage: {Name: "made-up"},
	brokenModelImage: {Name: "own-1", Failure: "model.json: format is missing"},
}

type fakeChords struct {
	wish  tunerWish
	room  *fakeAudio
	model chordsModel
}

func (c *fakeChords) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case modelStatePath:
		line, _ := json.Marshal(c.model)
		sendLines(w, r, func() ([]byte, <-chan struct{}) { return append(line, '\n'), nil })
	case takeChordsPath:
		c.sendTake(w, r)
	default:
		if asksForState(w, r) {
			c.sendState(w, r)
		}
	}
}

// sendState sends a line at each change, and one each second.
func (c *fakeChords) sendState(w http.ResponseWriter, r *http.Request) {
	var said []byte
	sent := time.Time{}
	for {
		now := time.Now()
		inputs := []chordsOfInput{}
		for _, each := range c.wish.inputs {
			inputs = append(inputs, c.room.chordsOf(each, now))
		}
		if next, _ := json.Marshal(inputs); !bytes.Equal(next, said) || now.Sub(sent) >= time.Second {
			line, _ := json.Marshal(chordsLine{Time: now.UnixNano(), Inputs: inputs})
			if _, err := w.Write(append(line, '\n')); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			said, sent = next, now
		}
		select {
		case <-time.After(chordLook):
		case <-r.Context().Done():
			return
		}
	}
}

// sendTake answers with three chords of the same length. Without the outbox, the finder can't read
// the files of a take.
func (c *fakeChords) sendTake(w http.ResponseWriter, r *http.Request) {
	from, wrong := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	frames, odd := strconv.ParseInt(r.URL.Query().Get("frames"), 10, 64)
	if c.wish.outbox == "" || wrong != nil || odd != nil {
		http.Error(w, "this chord finder has no outbox", http.StatusNotFound)
		return
	}
	var answer takeAnswer
	for place, name := range []string{"G", "D", "Em"} {
		answer.Chords = append(answer.Chords, recording.TakeChord{Name: name, From: from + int64(place)*frames/3, Frames: frames / 3})
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// struckChord is a chord that somebody played into a channel.
type struckChord struct {
	channel int
	name    string
	// to is zero while it sounds.
	from, to time.Time
}

// chordsOf says what the finder knows of an input.
func (f *fakeAudio) chordsOf(input chordsInput, now time.Time) chordsOfInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	says := chordsOfInput{Name: input.name}
	for _, each := range f.struck {
		switch {
		case !slices.Contains(input.numbers, each.channel):
		case !each.to.IsZero():
			says.Heard = append(says.Heard, chordHeard{Name: each.name, From: each.from.UnixNano(), To: each.to.UnixNano(), Sure: true})
		default:
			says.Now = &chordNow{Name: each.name, From: each.from.UnixNano(), Sure: now.Sub(each.from) >= chordIsSure}
		}
	}
	return says
}

// chordsLine is a line as the finder writes it.
type chordsLine struct {
	Time   int64           `json:"time,omitempty"`
	Inputs []chordsOfInput `json:"inputs"`
}

// chordsOfInput is what the finder knows of one input.
type chordsOfInput struct {
	Name string `json:"name"`
	// Beat is the length of a beat, and 0 while nobody knows it.
	Beat int64 `json:"beat"`
	// Now is absent while nothing sounds, and while nobody knows what a player hears. When Sure
	// is false, something sounds, and its name isn't known.
	Now  *chordNow  `json:"now,omitempty"`
	Next *chordNext `json:"next,omitempty"`
	// Heard has the chords before Now, the oldest first.
	Heard []chordHeard `json:"heard,omitempty"`
}

type chordNow struct {
	Name string `json:"name"`
	From int64  `json:"from"`
	Sure bool   `json:"sure"`
}

type chordNext struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
	Sure bool   `json:"sure"`
}

type chordHeard struct {
	Name string `json:"name"`
	From int64  `json:"from"`
	To   int64  `json:"to"`
	Sure bool   `json:"sure"`
}
