package main

// Where an old session has sound, from GET /sounds of the player
// (recorder/PLAYER.md). Somebody who opens the session as a song waits for it,
// and gets a layer for each input that has any.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// soundsPatience is how long the player has. A session from before
	// overview.jsonl has only its files, and two hours of 18 channels take
	// minutes.
	soundsPatience = 10 * time.Minute

	// soundsRetry is the wait after a failure. Nothing tells a client when a
	// player can read again.
	soundsRetry = 2 * time.Second
)

// sessionSounds is the answer of GET /sounds.
type sessionSounds struct {
	SampleRate int64 `json:"sampleRate"`
	Frames     int64 `json:"frames"`
	Sounds     map[string]struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
		// Heard is absent when the player couldn't read that second again, and
		// from a player that has no such field.
		Heard *int64 `json:"heard"`
	} `json:"sounds"`
	// Delay is how many frames after its note a Sequencer sounds. It is 0 when the
	// player doesn't know, and from a player that has no such field.
	Delay int64 `json:"delay"`
	// DelayUnfinished means that the player ended the search early, so another one
	// can find a delay, or a better one.
	DelayUnfinished bool `json:"delayUnfinished"`
}

// foundSounds is what control keeps of it.
type foundSounds struct {
	spans map[string]soundSpan
	delay int64
	// unfinished is an answer for this opening of the session only.
	unfinished bool
}

// soundFinder asks about the session that is open, and about no other one.
type soundFinder struct {
	ctx       context.Context
	running   *sync.WaitGroup
	transport http.RoundTripper
	changed   func()
	log       func(string)

	mu sync.Mutex
	// known has the answers by the UID of the session. A session that is over
	// never changes. An unfinished one goes when somebody leaves the session.
	known map[string]foundSounds
	// asked is the session and the player of the request that runs, and leave
	// ends it.
	asked string
	leave context.CancelFunc
	// why is the reason of the last failure, for the session failed.
	why, failed string
}

func newSoundFinder(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, changed func(), log func(string)) *soundFinder {
	return &soundFinder{ctx: ctx, running: running, transport: transport, changed: changed, log: log, known: map[string]foundSounds{}, leave: func() {}}
}

// find asks the player at an address about a session, until there is an answer or
// until the next call is about another one. A nil session is none. It returns at
// once.
func (s *soundFinder) find(address string, session *recording.Recording) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.known, func(uid string, found foundSounds) bool {
		return found.unfinished && (session == nil || session.Metadata.UID != uid)
	})
	asked := ""
	if session != nil && address != "" && s.known[session.Metadata.UID].spans == nil {
		asked = session.Metadata.UID + " " + address
	}
	if asked == s.asked {
		return
	}
	s.leave()
	s.asked, s.leave = asked, func() {}
	if asked == "" {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.leave = cancel
	uid, query := session.Metadata.UID, soundsQuery(session)
	s.running.Go(func() {
		defer cancel()
		for ctx.Err() == nil && !s.ask(ctx, address, uid, query) {
			select {
			case <-ctx.Done():
			case <-time.After(soundsRetry):
			}
		}
	})
}

// soundsQuery names the files of a session, and those with the notes of its
// Sequencers.
func soundsQuery(session *recording.Recording) url.Values {
	query := url.Values{"recording": {session.Metadata.UID}}
	if directory := session.Status.Archive.Directory; directory != "" {
		query.Set("directory", directory)
	}
	if podNotesBegan(session) {
		query.Set("pods", ofPodNotes.key(session))
		if directory := session.Status.Pods.Archive.Directory; directory != "" {
			query.Set("podsDirectory", directory)
		}
	}
	return query
}

// take returns what is known, by the UID of the session, how long after its note a
// Sequencer sounds in it, and why nothing is known.
func (s *soundFinder) take(uid string) (known map[string]map[string]soundSpan, delay int64, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found := s.known[uid]; found.spans != nil {
		return map[string]map[string]soundSpan{uid: found.spans}, found.delay, ""
	}
	if s.failed == uid {
		why = s.why
	}
	return nil, 0, why
}

// ask sends one request, and returns false when it has to go out again.
func (s *soundFinder) ask(ctx context.Context, address, uid string, query url.Values) bool {
	found, why, final := s.request(ctx, address, query)
	if ctx.Err() != nil {
		return true
	}
	s.mu.Lock()
	news := s.failed != uid || s.why != why
	if found != nil {
		s.known[uid] = *found
	} else {
		s.failed, s.why = uid, why
	}
	s.mu.Unlock()
	if news && found == nil {
		s.log(why)
	}
	s.changed()
	return final
}

// request returns the sounds, or why there are none. final means that another
// request would get the same answer.
func (s *soundFinder) request(ctx context.Context, address string, query url.Values) (found *foundSounds, why string, final bool) {
	const failure = "Couldn't tell which inputs have sound: "
	ctx, cancel := context.WithTimeout(ctx, soundsPatience)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/sounds?"+query.Encode(), nil)
	if err != nil {
		return nil, failure + err.Error(), true
	}
	response, err := s.transport.RoundTrip(request)
	if err != nil {
		return nil, failure + "the player isn't responding", false
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, failure + "it isn't in the archive", true
	case http.StatusServiceUnavailable:
		return nil, failure + "the player is busy", false
	default:
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return nil, fmt.Sprintf("%sthe player answered with %s: %s", failure, response.Status, strings.TrimSpace(string(said))), response.StatusCode == http.StatusBadRequest
	}
	var said sessionSounds
	if err := json.NewDecoder(response.Body).Decode(&said); err != nil {
		return nil, failure + "the reply was cut off", false
	}
	found = &foundSounds{spans: map[string]soundSpan{}, delay: said.Delay, unfinished: said.DelayUnfinished}
	for track, span := range said.Sounds {
		found.spans[track] = soundSpan{from: span.From, to: span.To, heard: *cmp.Or(span.Heard, &span.From)}
	}
	return found, "", true
}
