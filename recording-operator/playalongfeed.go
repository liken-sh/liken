package main

// The connections of control to the splitter: the state that the screen shows,
// and the parts that are out. A goroutine sends the parts, and the loop of
// control only says which ones it wants, so nothing here can delay a press.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	// backingSilence is how long the splitter can say nothing before control
	// connects again. It sends a line at least each second.
	backingSilence = 3 * time.Second

	// withoutTimeout limits one PUT of the parts, and withoutRetry is the wait
	// after one that failed. Nothing tells a client when it works again.
	withoutTimeout = 5 * time.Second
	withoutRetry   = time.Second
)

// backingFeed follows one splitter until it is stopped.
type backingFeed struct {
	address string
	stop    context.CancelFunc
	log     func(string)
	// ask wakes the goroutine that sends the parts.
	ask func()

	mu sync.Mutex
	// state is nil while the splitter doesn't answer.
	state *splitterState
	// heard and song have the peaks since the last call of take.
	heard, backing loudness
	// without is what the Recorder says, or nil before anybody said it.
	without *[]string
	// sent is the last body that the splitter accepted. It is empty after a
	// new connection, because a splitter that restarted plays nothing until
	// somebody tells it the parts.
	sent []byte
	// connection counts the connections that ended.
	connection int
}

func startBacking(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, address string, changed func(), log func(string)) *backingFeed {
	ctx, cancel := context.WithCancel(ctx)
	asked, ask := wakeups()
	f := &backingFeed{address: address, stop: cancel, log: log, ask: ask}
	stream := lineStream{program: componentSplitter, transport: transport, address: address, path: "/state", silence: backingSilence, ended: func() {
		f.mu.Lock()
		f.state, f.sent, f.heard, f.backing = nil, nil, loudness{}, loudness{}
		f.connection++
		f.mu.Unlock()
		changed()
	}}
	running.Go(func() {
		keepFollowing(ctx, stream, func(line []byte) error {
			state, err := readSplitterState(line)
			if err != nil {
				return err
			}
			f.mu.Lock()
			f.state = &state
			f.heard.add(measured(state.Heard.levels(), nil))
			f.backing.add(measured(state.Backing.levels(), nil))
			f.mu.Unlock()
			ask()
			changed()
			return nil
		})
	})
	running.Go(func() { f.sendParts(ctx, transport, asked) })
	return f
}

// levels returns both sides with a number for silence.
func (s sides) levels() []float64 {
	levels := []float64{silence, silence}
	for index, side := range []*float64{s.Left, s.Right} {
		if side != nil {
			levels[index] = *side
		}
	}
	return levels
}

// take returns what the splitter said last, and the peaks since the last line
// of the screen.
func (f *backingFeed) take() (state *splitterState, heard, backing []float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, slices.Clone(f.heard.peaks), slices.Clone(f.backing.peaks)
}

// shown starts the peaks of the next line of the screen.
func (f *backingFeed) shown() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heard.shown, f.backing.shown = true, true
}

// leaveOut says which parts nobody hears. It returns at once.
func (f *backingFeed) leaveOut(without []string) {
	f.mu.Lock()
	f.without = &without
	f.mu.Unlock()
	f.ask()
}

// unsent returns the body to send and the connection that it is for, or nil
// when the splitter has it. The splitter refuses a name that its model doesn't
// have, so those stay out.
func (f *backingFeed) unsent() ([]byte, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state == nil || len(f.state.Parts) == 0 || f.without == nil {
		return nil, 0
	}
	names := []string{}
	for _, part := range f.state.Parts {
		if slices.Contains(*f.without, part.Name) {
			names = append(names, part.Name)
		}
	}
	body, _ := json.Marshal(names)
	if bytes.Equal(body, f.sent) {
		return nil, 0
	}
	return body, f.connection
}

// accepted keeps what the splitter has. connection is the one that the body
// was sent during, because a new one can be to a splitter that restarted.
func (f *backingFeed) accepted(connection int, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connection == connection {
		f.sent = body
	}
}

// sendParts sends the parts once for each connection, and whenever they
// change.
func (f *backingFeed) sendParts(ctx context.Context, transport http.RoundTripper, asked <-chan struct{}) {
	logged := ""
	for {
		body, connection := f.unsent()
		if body == nil {
			select {
			case <-ctx.Done():
				return
			case <-asked:
			}
			continue
		}
		err := putWithout(ctx, transport, f.address, body)
		if err == nil {
			f.accepted(connection, body)
			logged = ""
			continue
		}
		if ctx.Err() == nil && err.Error() != logged {
			logged = err.Error()
			f.log("telling the splitter which parts are out: " + logged)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(withoutRetry):
		}
	}
}

func putWithout(ctx context.Context, transport http.RoundTripper, address string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, withoutTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+address+"/without", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.RoundTrip(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode/100 != 2 {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("the splitter answered PUT /without with %s: %s", response.Status, bytes.TrimSpace(said))
	}
	return nil
}
