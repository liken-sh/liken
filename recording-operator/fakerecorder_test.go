package main

// The recorders that answer GET /state in the pods of a test. They send
// the lines of recorder/testdata/state.jsonl, and follow the protocol of
// recorder/README.md: the last line at once, each new line, and the last
// line again after 10 seconds without a new one.

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The lines of state.jsonl, in the order of the file.
const (
	lineConnecting = iota
	lineCapturing
	lineOneGap
	lineSignalLost
	lineOutboxFull
	lineOutboxStalled
	lineStopped
	lineFallingBehind
	lineOutboxReserved
)

type fakeRecorders struct {
	server *apiservertest.Server
	lines  []string

	mu      sync.Mutex
	current string
	// backing is the last line of the recorders that save a song, and backingDown
	// refuses the connections to them.
	backing     string
	backingDown bool
	// pods is the last line of the recorders of the sequencers' notes.
	pods string
	// levels is the last line of GET /levels.
	levels string
	// notes is the last line of the listener's GET /notes, and history is
	// the answer to GET /overview.
	notes   string
	history string
	// clocks is the answer to GET /clocks. An older recorder has none, and "hangs" never
	// comes.
	clocks string
	// chords is the last line of the chord finder. Nothing
	// answers while it is empty.
	chords func() string
	// chordsAsked is what control asked that program for.
	chordsAsked string
	// band is the last line of the listener of the Sequencers.
	band string
	// keyboard answers GET /notes in place of notes, when a test sets it.
	keyboard func() string
	changed  chan struct{}
	// down refuses every connection, silent keeps an open one without any
	// line, and opened counts the requests that got an answer.
	down   bool
	silent bool
	opened int
	// splitter answers in the pods whose name says so.
	splitter *fakeSplitter
	// player answers in the pods whose name says so.
	player *fakePlayer
	tuners *fakeTuners
	// conductor answers in the pods whose name says so, once follow-clock runs.
	conductor *fakeConductor
	// clock is the last line of the conductor, and nothing answers while it is
	// empty (clockscreen_test.go).
	clock string
}

func startFakeRecorders(t *testing.T) *fakeRecorders {
	f := &fakeRecorders{lines: strings.Split(strings.TrimSpace(readTestdata(t, "state.jsonl")), "\n"), changed: make(chan struct{}), levels: `{"peaks":[]}`}
	f.current, f.backing, f.pods = f.lines[lineConnecting], f.lines[lineConnecting], f.lines[lineConnecting]
	f.splitter = newFakeSplitter(t)
	f.player = newFakePlayer(t)
	f.conductor = newFakeConductor()
	f.server = apiservertest.Start(t, f)
	return f
}

// RoundTrip refuses a connection as a pod does whose program doesn't
// listen yet.
func (f *fakeRecorders) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	down := f.down || f.backingDown && savesTheBacking(r.URL.Host)
	f.mu.Unlock()
	if f.tuners.has(r.URL.Host) {
		down = f.tuners.at(r.URL.Host) == nil || f.tuners.blocked.Load()
	} else if isChords(r.URL.Host) {
		f.mu.Lock()
		down = f.chords == nil
		f.mu.Unlock()
	}
	if isConductor(r.URL.Host) {
		down = f.conductor.program() == nil && f.clock == ""
	}
	if down {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return f.server.RoundTrip(r)
}

// savesTheBacking reports whether the pod at an address is a song's recorder.
func savesTheBacking(address string) bool { return strings.Contains(address, "-"+backingSuffix+":") }

func (f *fakeRecorders) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.Host, "-splitter") {
		f.splitter.ServeHTTP(w, r)
		return
	}
	if f.tuners.has(r.Host) {
		f.tuners.ServeHTTP(w, r)
		return
	}
	if isConductor(r.Host) && f.clock != "" {
		f.serveClock(w, r)
		return
	}
	if isConductor(r.Host) {
		f.conductor.program().ServeHTTP(w, r)
		return
	}
	if strings.Contains(r.Host, "-player") {
		f.player.ServeHTTP(w, r)
		return
	}
	switch r.URL.Path {
	case "/levels":
		f.serveEachSecond(w, r, func() string { return f.levels })
		return
	case "/notes":
		f.serveEachSecond(w, r, func() string {
			if strings.Contains(r.Host, "-"+componentSequencerListener) {
				return f.band
			}
			if f.keyboard != nil {
				return f.keyboard()
			}
			return f.notes
		})
		return
	case "/overview", "/clocks":
		f.mu.Lock()
		answer := f.history
		if r.URL.Path == "/clocks" {
			answer = f.clocks
		}
		f.mu.Unlock()
		if answer == "hangs" {
			<-r.Context().Done()
			return
		}
		if answer == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, answer)
		return
	}
	if isChords(r.Host) {
		f.serveChords(w, r)
		return
	}
	if r.URL.Path != "/state" {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	f.opened++
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-ndjson")
	for {
		f.mu.Lock()
		line, changed, down, silent := f.current, f.changed, f.down, f.silent
		if savesTheBacking(r.Host) {
			line, down = f.backing, down || f.backingDown
		}
		if strings.Contains(r.Host, "-"+podsSuffix+":") {
			line = f.pods
		}
		f.mu.Unlock()
		if down {
			// This ends the connection without the last chunk, as a pod that
			// dies does.
			panic(http.ErrAbortHandler)
		}
		if !silent {
			_, _ = fmt.Fprintln(w, line)
		}
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(10 * time.Second):
		case <-r.Context().Done():
			return
		}
	}
}

// serveEachSecond repeats a line each second, as the listener does. The
// recorder sends its levels every 50 ms, and a test of a long session would
// take long with that.
func (f *fakeRecorders) serveEachSecond(w http.ResponseWriter, r *http.Request, of func() string) {
	for {
		f.mu.Lock()
		line, changed, down, silent := of(), f.changed, f.down, f.silent
		f.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		if !silent {
			_, _ = fmt.Fprintln(w, line)
		}
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(time.Second):
		case <-r.Context().Done():
			return
		}
	}
}

func (f *fakeRecorders) change(act func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	act()
	close(f.changed)
	f.changed = make(chan struct{})
}

// say sends a line of state.jsonl to every reader.
func (f *fakeRecorders) say(line int) { f.sayText(f.lines[line]) }

func (f *fakeRecorders) sayText(line string) { f.change(func() { f.current = line }) }

func (f *fakeRecorders) setDown(down bool) { f.change(func() { f.down = down }) }
