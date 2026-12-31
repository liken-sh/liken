package main

// GET /chords of the chord finder, the chords of one take of a song in layers. control asks for
// them right after the take, and the finder reads its sound from the outbox. It then has all of
// the sound and the beats of the song, so it names the chords better than while somebody plays.

import (
	"net/url"
	"strconv"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const takeChordsPath = "/chords"

// takeAnswer is the body of the answer. The places count from the start of the files.
type takeAnswer struct {
	Chords []recording.TakeChord `json:"chords"`
}

// takeQuestion is a take that control asks about, a part of some tracks of one session, which
// together are one sound.
type takeQuestion struct {
	uid string
	// tracks has the names of the tracks, without .wav.
	tracks     []string
	sampleRate int
	// from is the first frame of the files, and frames is the length.
	from, frames int64
	// grid is nil for a take without a tempo.
	grid *beatGrid
}

// beatGrid is a tempo that people played to. With it, a chord begins on a beat.
type beatGrid struct {
	// first is a frame of the files on which a bar begins. It can be before the take.
	first int64
	// length is how many frames a beat has, and meter how many beats a bar.
	length float64
	meter  int
}

func (q takeQuestion) query() url.Values {
	query := url.Values{"recording": {q.uid}, "track": q.tracks}
	set := func(name string, value int64) { query.Set(name, strconv.FormatInt(value, 10)) }
	set("rate", int64(q.sampleRate))
	set("from", q.from)
	set("frames", q.frames)
	if q.grid != nil {
		set("beat", q.grid.first)
		query.Set("beatFrames", strconv.FormatFloat(q.grid.length, 'f', -1, 64))
		set("beats", int64(q.grid.meter))
	}
	return query
}
