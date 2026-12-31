package main

// GET /chords of the chord finder, the chords of one take of a song in layers. control asks for
// them right after the take, and the finder reads its sound from the outbox. It then has all of
// the sound and the beats of the song, so it names the chords better than while somebody plays.
//
// The outbox is mounted read-only, and only the names of chords leave this program. A reader
// names a session and its tracks, and os.Root keeps every name inside the outbox.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	takeChordsPath = "/chords"

	// longestTake is far more than anybody plays, and keeps a sum of places in range.
	longestTake = 1 << 40

	// mostTracks is what the inputs of a take can have (deploy/songs-crd.yaml).
	mostTracks = 64
)

// takeAnswer is the body of the answer. The places count from the start of the files.
type takeAnswer struct {
	Chords []recording.TakeChord `json:"chords"`
}

// takeQuestion is a take that somebody asks about.
type takeQuestion struct {
	uid string
	trackStretch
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

func readTakeQuestion(query url.Values) (takeQuestion, error) {
	q := takeQuestion{uid: query.Get("recording"), trackStretch: trackStretch{tracks: query["track"]}}
	var wrong error
	number := func(name string, least, most int64) int64 {
		value, err := strconv.ParseInt(query.Get(name), 10, 64)
		if wrong == nil && (err != nil || value < least || value > most) {
			wrong = fmt.Errorf("%s is %q, want a number from %d to %d", name, query.Get(name), least, most)
		}
		return value
	}
	q.sampleRate = int(number("rate", 8000, 192000))
	q.from, q.frames = number("from", 0, longestTake), number("frames", 1, longestTake)
	if query.Has("beat") || query.Has("beatFrames") || query.Has("beats") {
		length, err := strconv.ParseFloat(query.Get("beatFrames"), 64)
		// 20 to 1000 beats a minute, and the comparison is false for a NaN too.
		if rate := float64(q.sampleRate); err != nil || !(length >= rate*0.06 && length <= rate*3) {
			wrong = fmt.Errorf("beatFrames is %q, want the length of a beat from 0.06 to 3 seconds in frames", query.Get("beatFrames"))
		}
		q.grid = &beatGrid{first: number("beat", -longestTake, longestTake), length: length, meter: int(number("beats", 1, 64))}
	}
	switch isName := dnsLabel.MatchString; {
	case !isName(strings.ToLower(q.uid)):
		return q, fmt.Errorf("recording is %q, want the uid of a Recording", q.uid)
	case len(q.tracks) == 0 || len(q.tracks) > mostTracks:
		return q, fmt.Errorf("there are %d values of track, want 1 to %d", len(q.tracks), mostTracks)
	case slices.ContainsFunc(q.tracks, func(name string) bool { return !isName(name) }):
		return q, fmt.Errorf("track is %q, want the names of tracks", q.tracks)
	}
	return q, wrong
}

// sendTakeChords answers a question. One runs at a time, because the names that are on the
// screen now come first.
func (p *chordsProgram) sendTakeChords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	question, err := readTakeQuestion(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if p.wish.outbox == "" {
		http.Error(w, "this chord finder has no outbox, because the Recorder has no spec.layers or the outbox can't be shared", http.StatusNotFound)
		return
	}
	select {
	case p.taking <- struct{}{}:
		defer func() { <-p.taking }()
	case <-r.Context().Done():
		return
	}
	began := time.Now()
	chords, err := p.chordsOfTake(r, question)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNoTrack):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	default:
		// A file that still grows has the end of the take a moment later.
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	p.log(fmt.Sprintf("found %s in a take of %v in %v", count(len(chords), "chord"),
		(time.Duration(question.frames) * time.Second / time.Duration(question.sampleRate)).Round(time.Second), time.Since(began).Round(time.Millisecond)))
	answer := takeAnswer{settledChords(chords, question.sampleRate)}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

// settledChords leaves out what isn't sure for less than a second. That is most often the ring of
// two chords at a change.
func settledChords(heard []placedName, rate int) []recording.TakeChord {
	chords := []recording.TakeChord{}
	for _, chord := range heard {
		if chord.name != "" || chord.frames >= int64(rate) {
			chords = append(chords, recording.TakeChord{Name: chord.name, From: chord.from, Frames: chord.frames})
		}
	}
	return chords
}

func (p *chordsProgram) chordsOfTake(r *http.Request, question takeQuestion) ([]placedName, error) {
	outbox, err := os.OpenRoot(p.wish.outbox)
	if err != nil {
		return nil, fmt.Errorf("opening the outbox: %w", err)
	}
	defer func() { _ = outbox.Close() }()
	stretch := question.trackStretch
	if stretch.root, err = outbox.OpenRoot(question.uid); err != nil {
		return nil, fmt.Errorf("opening the session: %w", err)
	}
	defer func() { _ = stretch.root.Close() }()
	return chordsOfStretch(r.Context(), stretch, p.net)
}
