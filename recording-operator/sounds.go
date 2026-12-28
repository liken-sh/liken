package main

// Where an old session has sound, from GET /sounds of the player
// (recorder/PLAYER.md). Somebody who opens the session as a song waits for it,
// and gets a layer for each input that has any.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	} `json:"sounds"`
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
	// never changes.
	known map[string]map[string]soundSpan
	// asked is the session and the player of the request that runs, and leave
	// ends it.
	asked string
	leave context.CancelFunc
	// why is the reason of the last failure, for the session failed.
	why, failed string
}

func newSoundFinder(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, changed func(), log func(string)) *soundFinder {
	return &soundFinder{ctx: ctx, running: running, transport: transport, changed: changed, log: log, known: map[string]map[string]soundSpan{}, leave: func() {}}
}

// find asks the player at an address about a session, until there is an answer or
// until the next call is about another one. A nil session is none. It returns at
// once.
func (s *soundFinder) find(address string, session *recording.Recording) {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := ""
	if session != nil && address != "" && s.known[session.Metadata.UID] == nil {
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
	uid, directory := session.Metadata.UID, session.Status.Archive.Directory
	s.running.Go(func() {
		defer cancel()
		for ctx.Err() == nil && !s.ask(ctx, address, uid, directory) {
			select {
			case <-ctx.Done():
			case <-time.After(soundsRetry):
			}
		}
	})
}

// take returns what is known, by the UID of the session, and why a session isn't.
func (s *soundFinder) take(uid string) (known map[string]map[string]soundSpan, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if spans := s.known[uid]; spans != nil {
		return map[string]map[string]soundSpan{uid: spans}, ""
	}
	if s.failed == uid {
		why = s.why
	}
	return nil, why
}

// ask sends one request, and returns false when it has to go out again.
func (s *soundFinder) ask(ctx context.Context, address, uid, directory string) bool {
	found, why, final := s.request(ctx, address, uid, directory)
	if ctx.Err() != nil {
		return true
	}
	s.mu.Lock()
	news := s.failed != uid || s.why != why
	if found != nil {
		s.known[uid] = found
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
func (s *soundFinder) request(ctx context.Context, address, uid, directory string) (found map[string]soundSpan, why string, final bool) {
	const failure = "Nobody knows which inputs of the session have sound, because "
	ctx, cancel := context.WithTimeout(ctx, soundsPatience)
	defer cancel()
	query := url.Values{"recording": {uid}}
	if directory != "" {
		query.Set("directory", directory)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/sounds?"+query.Encode(), nil)
	if err != nil {
		return nil, failure + err.Error(), true
	}
	response, err := s.transport.RoundTrip(request)
	if err != nil {
		return nil, failure + "the player doesn't answer", false
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, failure + "the archive doesn't have it", true
	case http.StatusServiceUnavailable:
		return nil, failure + "the player reads other sessions now", false
	default:
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return nil, fmt.Sprintf("%sthe player answered with %s: %s", failure, response.Status, strings.TrimSpace(string(said))), response.StatusCode == http.StatusBadRequest
	}
	var said sessionSounds
	if err := json.NewDecoder(response.Body).Decode(&said); err != nil {
		return nil, failure + "the player's answer ended early", false
	}
	found = map[string]soundSpan{}
	for track, span := range said.Sounds {
		found[track] = soundSpan{span.From, span.To}
	}
	return found, "", true
}
