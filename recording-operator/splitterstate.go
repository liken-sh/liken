package main

// The state of the splitter, a stream of JSON lines like the recorder's.
// splitter/README.md documents it, and splitter/testdata/state.jsonl has
// examples of the lines. The operator reads it for PlayAlongReady and for the
// parts of the model, and control reads it for the screen
// (playalongfeed.go).

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	backingLoading = "loading"
	backingFailed  = "failed"

	// splitterSilence is how long the splitter can say nothing before its
	// reader connects again. It sends a line at least each second.
	splitterSilence = 5 * time.Second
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
	// time when the sound goes out.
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
		if _, known := keyCodes[state.Parts[index].Key]; !known {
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

// splitterReader follows the state of one splitter for the operator.
type splitterReader struct {
	address string
	cancel  context.CancelFunc
	done    chan struct{}

	mu   sync.Mutex
	held splitterReading
}

// splitterReading is what the operator knows about a splitter. state is nil
// before the first line, and failure says why there is none now.
type splitterReading struct {
	state   *splitterState
	failure error
}

func (r *splitterReader) read() splitterReading {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held
}

// change stores a reading, and reports whether the operator has to act on it.
func (r *splitterReader) change(next splitterReading) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	last := r.held
	if next.state == nil {
		next.state = last.state
	}
	r.held = next
	return (last.failure == nil) != (next.failure == nil) || last.state == nil && next.state != nil ||
		last.state != nil && last.state.differs(*next.state)
}

func (r *splitterReader) run(ctx context.Context, transport http.RoundTripper, changed func()) {
	defer close(r.done)
	contact, delay := time.Now(), firstReconnect
	stream := lineStream{program: componentSplitter, transport: transport, address: r.address, path: "/state", silence: splitterSilence}
	for {
		err := stream.follow(ctx, func(line []byte) error {
			state, err := readSplitterState(line)
			if err != nil {
				return err
			}
			contact, delay = time.Now(), firstReconnect
			if r.change(splitterReading{state: &state}) {
				changed()
			}
			return nil
		})
		if ctx.Err() == nil && time.Since(contact) >= unreachableAfter && r.change(splitterReading{failure: err}) {
			changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, maxReconnect)
	}
}

// splitterReaders has one reader for each splitter that runs, by the UID of
// its Recorder.
type splitterReaders struct {
	ctx       context.Context
	transport http.RoundTripper
	changed   func()
	running   map[string]*splitterReader
}

// read returns what a splitter said, and starts to follow it when it has a new
// address.
func (s *splitterReaders) read(recorder, address string) splitterReading {
	if held, found := s.running[recorder]; found {
		if held.address == address {
			return held.read()
		}
		s.stop(recorder)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	reader := &splitterReader{address: address, cancel: cancel, done: make(chan struct{})}
	s.running[recorder] = reader
	go reader.run(ctx, s.transport, s.changed)
	return splitterReading{}
}

// stop returns when the connection is closed.
func (s *splitterReaders) stop(recorder string) {
	if held, found := s.running[recorder]; found {
		held.cancel()
		<-held.done
		delete(s.running, recorder)
	}
}

// keepOnly stops the readers of the Recorders that no longer exist.
func (s *splitterReaders) keepOnly(existing map[string]bool) {
	for recorder := range s.running {
		if !existing[recorder] {
			s.stop(recorder)
		}
	}
}
