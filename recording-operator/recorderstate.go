package main

// The recorder's state, which the operator reads as a stream from each
// recorder's pod. recorder/README.md documents the protocol, and
// recorder/testdata/state.jsonl has examples of the lines.

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

const (
	// statePort is the port of GET /state.
	statePort = 8080

	// silenceLimit is how long the stream can be silent. The recorder
	// repeats its state every 10 seconds, so a silent connection is one
	// whose other end is gone.
	silenceLimit = 25 * time.Second

	// The wait before the operator connects again starts at
	// firstReconnect and doubles up to maxReconnect. Nothing tells a client
	// when a server listens again.
	firstReconnect = time.Second
	maxReconnect   = 30 * time.Second

	// unreachableAfter is how long the operator goes without a line before
	// it reports that. A pod whose container has just started, or whose
	// connection was cut, usually answers sooner.
	unreachableAfter = 10 * time.Second

	// gapInterval is the shortest time between two reports of nothing but
	// more gaps. A sound card that drops samples can add many gaps each
	// second, and each report is a write of the Recording's status.
	gapInterval = 10 * time.Second
)

// recorderState is one line of the stream.
type recorderState struct {
	Capturing bool   `json:"capturing"`
	Reason    string `json:"reason,omitempty"`
	// Message says why Capturing is false. While it is true, the message is
	// a warning that the disk is falling behind.
	Message         string     `json:"message,omitempty"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	Frames          int64      `json:"frames"`
	SampleRate      int64      `json:"sampleRate,omitempty"`
	Gaps            int        `json:"gaps"`
	GapFrames       int64      `json:"gapFrames"`
	OutboxFreeBytes *int64     `json:"outboxFreeBytes,omitempty"`
	// Clock is nil until the recorder has saved audio, and with a recorder
	// from before the layers of a song.
	Clock *filesClock `json:"clock,omitempty"`
	// Notes has the instruments of the session file by their names.
	Notes map[string]noteState `json:"notes,omitempty"`
}

// differs reports whether a person would care about the change from one
// state to the next, apart from the number of gaps. A message can have a
// value that changes all the time, such as the free space.
func (s recorderState) differs(next recorderState) bool {
	return s.Capturing != next.Capturing || s.Reason != next.Reason || !sameTime(s.StartedAt, next.StartedAt) || s.hasAudio() != next.hasAudio() || notesDiffer(s.Notes, next.Notes)
}

func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// hasAudio reports whether the recorder has saved audio. The archive then
// has to have every file (archivereport.go).
func (s recorderState) hasAudio() bool { return s.StartedAt != nil || s.Frames > 0 }

// reading is what the operator knows about one recorder. Both fields are
// nil before the first contact. After the operator lost the recorder,
// failure says why.
type reading struct {
	state   *recorderState
	failure error
	outbox  outboxWarnings
	// missing is how much audio the recorder lost after it had saved it, or
	// 0. The first loss stays.
	missing time.Duration
	// claimed has the requests for MIDI ports of the recorder's pod.
	claimed []string
}

// stateReader follows the state of one pod.
type stateReader struct {
	pod, address string
	transport    http.RoundTripper
	changed      func()
	cancel       context.CancelFunc
	done         chan struct{}

	mu sync.Mutex
	// tracks is how many tracks fill the outbox.
	tracks    int
	published reading
	saved     savedAudio
	// newest is the last state, also when nothing about it was news.
	newest recorderState
	// tellsClocks is true for a session with a clock, whose tempo needs each line.
	// missed has the lines that came later (missedclocks.go).
	tellsClocks bool
	missed      []filesClock
	// gapsAt is when the published state last had a new number of gaps.
	gapsAt time.Time
}

func (r *stateReader) read() reading {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.published
}

// receive publishes a state when it differs from the last one in a way
// that a person would care about.
func (r *stateReader) receive(next recorderState) {
	r.mu.Lock()
	next.Clock.follow(r.newest.Clock, next.SampleRate)
	r.newest = next
	held := r.published
	moreGaps := held.state != nil && held.state.Gaps != next.Gaps
	outbox := held.outbox.after(next, r.tracks, time.Now())
	saved, missing := r.saved.after(next)
	r.saved = saved
	if held.missing > 0 {
		missing = held.missing
	}
	news := held.state == nil || missing != held.missing || outbox.differs(held.outbox) || held.failure != nil || held.state.differs(next) || (moreGaps && time.Since(r.gapsAt) >= gapInterval)
	if news {
		r.published.state, r.published.failure = &next, nil
		if moreGaps {
			r.gapsAt = time.Now()
		}
	}
	r.published.outbox, r.published.missing = outbox, missing
	r.mu.Unlock()
	if news {
		r.changed()
	}
}

// lose publishes that the recorder can't be reached. It keeps the first
// cause, because each attempt can fail in its own way.
func (r *stateReader) lose(cause error) {
	r.mu.Lock()
	news := r.published.failure == nil
	if news {
		r.published.failure = cause
	}
	r.mu.Unlock()
	if news {
		r.changed()
	}
}

func (r *stateReader) run(ctx context.Context) {
	defer close(r.done)
	contact, delay := time.Now(), firstReconnect
	for {
		stream := lineStream{transport: r.transport, address: r.address, path: "/state", silence: silenceLimit}
		err := stream.follow(ctx, func(line []byte) error {
			var state recorderState
			if err := json.Unmarshal(line, &state); err != nil {
				return err
			}
			contact, delay = time.Now(), firstReconnect
			r.recall(ctx, state)
			r.receive(state)
			return nil
		})
		if ctx.Err() == nil && time.Since(contact) >= unreachableAfter {
			r.lose(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, maxReconnect)
	}
}

// stateReaders has one reader for each recorder's pod that runs.
type stateReaders struct {
	ctx       context.Context
	transport http.RoundTripper
	changed   func()
	running   map[string]*stateReader // by the Recording's UID
	// saved has the audio that the last reader of each Recording heard of,
	// so that a new pod's states are compared with the old one's.
	saved map[string]savedAudio
}

// read returns what the operator knows of a Recording's recorder, and
// starts to follow the pod when it is a new one. tellsClocks is true when the clocks that
// the operator missed count too.
func (s *stateReaders) read(recording, pod, address string, tracks int, tellsClocks bool) reading {
	if held, found := s.running[recording]; found {
		if held.pod == pod && held.address == address {
			return held.read()
		}
		s.stop(recording)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	reader := &stateReader{pod: pod, address: address, tracks: tracks, tellsClocks: tellsClocks, transport: s.transport, changed: s.changed, cancel: cancel, done: make(chan struct{}), saved: s.saved[recording]}
	s.running[recording] = reader
	go reader.run(ctx)
	return reading{}
}

// fill notes how many tracks fill the outbox of a Recording from now on.
func (s *stateReaders) fill(recording string, tracks int) {
	if held, found := s.running[recording]; found {
		held.mu.Lock()
		held.tracks = tracks
		held.mu.Unlock()
	}
}

// savedFrames returns how much audio the recorder of a Recording said that it
// saved, or 0 when this process heard of none.
func (s *stateReaders) savedFrames(recording string) int64 {
	if held, found := s.running[recording]; found {
		held.mu.Lock()
		defer held.mu.Unlock()
		return held.saved.frames
	}
	return s.saved[recording].frames
}

// clock returns which frame of a Recording's files belongs to which moment, at most
// about a second old, and the rate of the files. It is nil while nothing is known.
func (s *stateReaders) clock(recording string) (*filesClock, int64) {
	held, found := s.running[recording]
	if !found {
		return nil, 0
	}
	held.mu.Lock()
	defer held.mu.Unlock()
	return held.newest.Clock, held.newest.SampleRate
}

// stop ends a Recording's reader, and returns when its connection is
// closed.
func (s *stateReaders) stop(recording string) {
	if held, found := s.running[recording]; found {
		held.cancel()
		<-held.done
		s.saved[recording] = held.saved
		delete(s.running, recording)
	}
}

// keepOnly stops the readers of the Recordings that no longer exist.
func (s *stateReaders) keepOnly(existing map[string]bool) {
	for recording := range s.running {
		if !existing[recording] {
			s.stop(recording)
		}
	}
	forget(s.saved, existing)
}

// filesClock says which frame of a recorder's files belongs to which position
// of PipeWire's clock (recorder/README.md, The clock in the state).
type filesClock struct {
	ID          uint32 `json:"id"`
	Cookie      uint32 `json:"cookie"`
	Position    int64  `json:"position"`
	Nanoseconds int64  `json:"nanoseconds"`
	Frame       int64  `json:"frame"`
	// whole is the moment of the last line before the files missed sound again.
	whole int64
	// since is the moment of the first line that this process heard.
	since int64
}
