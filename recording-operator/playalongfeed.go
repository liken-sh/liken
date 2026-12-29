package main

// The connections of control to the splitter: the state that the screen shows, and
// what the splitter plays. A goroutine sends that, and the loop of control only
// says what it wants, so nothing here can delay a press.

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

	// withoutTimeout limits one PUT, and withoutRetry is the wait after one that
	// failed. Nothing tells a client when it works again.
	withoutTimeout = 5 * time.Second
	withoutRetry   = time.Second
)

// backingFeed follows one splitter until it is stopped.
type backingFeed struct {
	address string
	stop    context.CancelFunc
	log     func(string)
	// ask wakes the goroutine that sends what the splitter plays.
	ask func()

	mu sync.Mutex
	// state is nil while the splitter doesn't answer.
	state *splitterState
	// heard and song have the peaks since the last call of take.
	heard, backing loudness
	// direct is what the mixer says, and without what the Recorder says. Each is
	// nil before anybody said it.
	direct  *bool
	without *[]string
	// sent has the last body that the splitter accepted at each path. It is empty
	// after a new connection, because a splitter that restarted plays nothing
	// until somebody tells it the parts, and doesn't know that it has to rest.
	sent map[string][]byte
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
	running.Go(func() { f.send(ctx, transport, asked) })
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

// tell says whether the splitter rests, because people hear the phone itself, and
// which parts nobody hears otherwise. Without a direct, the splitter keeps the mode
// that it has. A control that restarts would otherwise play the split song over an
// open phone, until the mixer says something. It returns at once.
func (f *backingFeed) tell(direct *bool, without []string) {
	f.mu.Lock()
	f.direct, f.without = direct, &without
	f.mu.Unlock()
	f.ask()
}

// splitterChange is one PUT. connection is the one that it is for.
type splitterChange struct {
	path       string
	body       []byte
	connection int
}

// The paths of the PUTs, as splitter/README.md has them.
const (
	pathDirect  = "/direct"
	pathWithout = "/without"
)

// unsent returns what to send next, or nil when the splitter has everything. The
// parts come second, because a splitter that has them plays the song. It refuses
// a name that its model doesn't have, so those stay out.
func (f *backingFeed) unsent() *splitterChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state == nil || f.without == nil {
		return nil
	}
	change := func(path string, wanted any) *splitterChange {
		body, _ := json.Marshal(wanted)
		if bytes.Equal(body, f.sent[path]) {
			return nil
		}
		return &splitterChange{path, body, f.connection}
	}
	if f.direct != nil {
		if next := change(pathDirect, *f.direct); next != nil {
			return next
		}
	}
	if len(f.state.Parts) == 0 {
		return nil
	}
	names := []string{}
	for _, part := range f.state.Parts {
		if slices.Contains(*f.without, part.Name) {
			names = append(names, part.Name)
		}
	}
	return change(pathWithout, names)
}

// accepted keeps what the splitter has, unless there is a new connection, which
// can be to a splitter that restarted.
func (f *backingFeed) accepted(change splitterChange) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connection != change.connection {
		return
	}
	if f.sent == nil {
		f.sent = map[string][]byte{}
	}
	f.sent[change.path] = change.body
}

// send sends everything once for each connection, and whenever it changes.
func (f *backingFeed) send(ctx context.Context, transport http.RoundTripper, asked <-chan struct{}) {
	logged := ""
	for {
		change := f.unsent()
		if change == nil {
			select {
			case <-ctx.Done():
				return
			case <-asked:
			}
			continue
		}
		err := putChange(ctx, transport, f.address, *change)
		if err == nil {
			f.accepted(*change)
			logged = ""
			continue
		}
		if ctx.Err() == nil && err.Error() != logged {
			logged = err.Error()
			f.log("telling the splitter what to play: " + logged)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(withoutRetry):
		}
	}
}

func putChange(ctx context.Context, transport http.RoundTripper, address string, change splitterChange) error {
	ctx, cancel := context.WithTimeout(ctx, withoutTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+address+change.path, bytes.NewReader(change.body))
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
		return fmt.Errorf("the splitter answered PUT %s with %s: %s", change.path, response.Status, bytes.TrimSpace(said))
	}
	return nil
}
