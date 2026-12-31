package main

// The recorder of the session on the screen. control reads its state and
// its levels as long as the session is shown.

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

const (
	// The wait before control connects again. It is shorter than the
	// operator's, because a person is watching. Nothing tells a client when
	// a server listens again.
	firstRelisten = 250 * time.Millisecond
	maxRelisten   = 2 * time.Second

	// levelsSilence is long enough for a machine under load.
	levelsSilence = 3 * time.Second
)

// recorderFeed follows one recorder until it is stopped.
type recorderFeed struct {
	address string
	tracks  int
	changed func()
	cancel  context.CancelFunc
	running sync.WaitGroup

	mu    sync.Mutex
	heard hearing
	// levels has what arrived since the last call of take.
	levels loudness
}

func startFeed(ctx context.Context, transport http.RoundTripper, address string, tracks int, changed func()) *recorderFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &recorderFeed{address: address, tracks: tracks, changed: changed, cancel: cancel, heard: hearing{since: time.Now()}}
	f.running.Go(func() {
		keepFollowing(ctx, lineStream{transport: transport, address: address, path: "/state", silence: idleContact, ended: f.loseState}, f.hearState)
	})
	f.running.Go(func() {
		keepFollowing(ctx, lineStream{transport: transport, address: address, path: "/levels", silence: levelsSilence}, f.hearLevels)
	})
	return f
}

// stop returns when both connections are closed.
func (f *recorderFeed) stop() {
	f.cancel()
	f.running.Wait()
}

// take returns what the recorder said last, without its peaks, and the
// levels since the last call.
func (f *recorderFeed) take() (hearing, loudness) {
	f.mu.Lock()
	defer f.mu.Unlock()
	levels := f.levels
	f.levels = loudness{}
	return f.heard, levels
}

// keepFollowing connects again whenever a stream ends.
func keepFollowing(ctx context.Context, stream lineStream, receive func(line []byte) error) {
	delay := firstRelisten
	for ctx.Err() == nil {
		err := stream.follow(ctx, func(line []byte) error {
			delay = firstRelisten
			return receive(line)
		})
		if stream.ended != nil {
			stream.ended()
		}
		if stream.failed != nil {
			stream.failed(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		delay = min(2*delay, maxRelisten)
	}
}

func (f *recorderFeed) hearState(line []byte) error {
	var state recorderState
	if err := json.Unmarshal(line, &state); err != nil {
		return err
	}
	f.mu.Lock()
	f.heard.state, f.heard.stateAt, f.heard.lost = &state, time.Now(), false
	f.heard.warnings = f.heard.warnings.after(state, f.tracks, time.Now())
	f.mu.Unlock()
	f.changed()
	return nil
}

// loseState forgets what the recorder said, because its connection ended. A
// recorder that was killed can't say that it stopped saving. The state's
// time limit is only for a connection that stays open and goes silent.
func (f *recorderFeed) loseState() {
	f.mu.Lock()
	had := f.heard.state != nil
	f.heard.state, f.heard.lost = nil, f.heard.lost || had
	f.mu.Unlock()
	if had {
		f.changed()
	}
}

func (f *recorderFeed) hearLevels(line []byte) error {
	var levels struct {
		Peaks []float64 `json:"peaks"`
		RMS   []float64 `json:"rms"`
	}
	if err := json.Unmarshal(line, &levels); err != nil {
		return err
	}
	f.mu.Lock()
	f.levels.add(measured(levels.Peaks, levels.RMS))
	f.heard.peaksAt = time.Now()
	f.mu.Unlock()
	f.changed()
	return nil
}
