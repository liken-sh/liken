package main

// The player that answers GET /state in a test, with the lines of
// recorder/testdata/play-state.jsonl.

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
	lines []string

	mu      sync.Mutex
	current string
	changed chan struct{}
	// down ends every connection and takes no new one.
	down bool
}

func newFakePlayer(t *testing.T) *fakePlayer {
	t.Helper()
	p := &fakePlayer{lines: strings.Split(strings.TrimSpace(readTestdata(t, "play-state.jsonl")), "\n"), changed: make(chan struct{})}
	p.current = p.lines[0]
	return p
}

func (p *fakePlayer) change(act func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	act()
	close(p.changed)
	p.changed = make(chan struct{})
}

// says sends the first of the examples with this state.
func (p *fakePlayer) says(state string) {
	at := slices.IndexFunc(p.lines, func(line string) bool { return strings.Contains(line, `"state":"`+state+`"`) })
	p.change(func() { p.current = p.lines[at] })
}

func (p *fakePlayer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/state" {
		http.NotFound(w, r)
		return
	}
	for {
		p.mu.Lock()
		line, changed, down := p.current, p.changed, p.down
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
