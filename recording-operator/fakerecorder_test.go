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
)

type fakeRecorders struct {
	server *apiservertest.Server
	lines  []string

	mu      sync.Mutex
	current string
	// levels is the last line of GET /levels.
	levels  string
	changed chan struct{}
	// down refuses every connection, silent keeps an open one without any
	// line, and opened counts the requests that got an answer.
	down   bool
	silent bool
	opened int
}

func startFakeRecorders(t *testing.T) *fakeRecorders {
	f := &fakeRecorders{lines: strings.Split(strings.TrimSpace(readTestdata(t, "state.jsonl")), "\n"), changed: make(chan struct{}), levels: `{"peaks":[]}`}
	f.current = f.lines[lineConnecting]
	f.server = apiservertest.Start(t, f)
	return f
}

// RoundTrip refuses a connection as a pod does whose program doesn't
// listen yet.
func (f *fakeRecorders) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return f.server.RoundTrip(r)
}

func (f *fakeRecorders) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/levels" {
		f.serveLevels(w, r)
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

// serveLevels repeats the line each second and not every 50 ms, so that a
// test of a long session doesn't take long.
func (f *fakeRecorders) serveLevels(w http.ResponseWriter, r *http.Request) {
	for {
		f.mu.Lock()
		line, changed, down, silent := f.levels, f.changed, f.down, f.silent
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
