package main

// The player that answers in a test. The operator reads only its state, so this one
// repeats an example of recorder/testdata/play-state.jsonl.

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakePlayer struct {
	// lines are the examples of play-state.jsonl.
	lines []string

	mu      sync.Mutex
	changed chan struct{}
	line    string
	// down refuses every connection and ends the open ones.
	down bool
}

func newFakePlayer(t *testing.T) *fakePlayer {
	t.Helper()
	p := &fakePlayer{lines: linesOf(t, "play-state.jsonl"), changed: make(chan struct{})}
	p.says("idle")
	return p
}

// change updates the fake under its lock, and sends a line.
func (p *fakePlayer) change(act func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	act()
	close(p.changed)
	p.changed = make(chan struct{})
}

// says sends the first of the examples with this state, from now on.
func (p *fakePlayer) says(state string) {
	at := slices.IndexFunc(p.lines, func(line string) bool { return strings.Contains(line, `"state":"`+state+`"`) })
	p.change(func() { p.line = p.lines[at] })
}

func (p *fakePlayer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method+" "+r.URL.Path != "GET /state" {
		http.NotFound(w, r)
		return
	}
	for {
		p.mu.Lock()
		line, changed, down := p.line, p.changed, p.down
		p.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		_, _ = fmt.Fprintln(w, line)
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(time.Second):
		case <-r.Context().Done():
			return
		}
	}
}

func linesOf(t *testing.T, name string) []string {
	t.Helper()
	return strings.Split(strings.TrimSpace(readTestdata(t, name)), "\n")
}
