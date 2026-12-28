package main

// The splitter that answers in a test. It sends the lines of
// splitter/testdata/state.jsonl, and takes the parts as splitter/README.md
// says.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The lines of the splitter's state.jsonl, in the order of the file.
const (
	backingLineLoading = iota
	backingLineSilent
	backingLineStarting
	backingLinePlaying
	backingLinePlayingOn
	backingLineLate
	backingLineFailed
	backingLineNoModel
)

type fakeSplitter struct {
	lines []string

	mu      sync.Mutex
	current string
	changed chan struct{}
	// down ends every connection and takes no new one. hangs keeps each PUT
	// without an answer, and refuses answers it with a fault.
	down, hangs, refuses bool
	// out has the parts of the last PUT that it accepted since its start. It is
	// nil before one, and its lines then say what the example says.
	out []string
	// got has the body of each PUT that it answered or that hangs.
	got []string
}

func newFakeSplitter(t *testing.T) *fakeSplitter {
	t.Helper()
	body, err := os.ReadFile("splitter/testdata/state.jsonl")
	if err != nil {
		t.Fatalf("reading the splitter's examples: %v", err)
	}
	s := &fakeSplitter{lines: strings.Split(strings.TrimSpace(string(body)), "\n"), changed: make(chan struct{})}
	s.current = s.lines[backingLineSilent]
	return s
}

func (s *fakeSplitter) change(act func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	act()
	close(s.changed)
	s.changed = make(chan struct{})
}

// says sends one of the lines of the examples.
func (s *fakeSplitter) says(line int) { s.change(func() { s.current = s.lines[line] }) }

// puts returns the body of every PUT.
func (s *fakeSplitter) puts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

func (s *fakeSplitter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /state":
		s.serveState(w, r)
	case "PUT /without":
		s.take(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *fakeSplitter) serveState(w http.ResponseWriter, r *http.Request) {
	for {
		s.mu.Lock()
		line, changed, down := s.line(), s.changed, s.down
		if down {
			s.out = nil
		}
		s.mu.Unlock()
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

// line returns the current line with the parts that are out.
func (s *fakeSplitter) line() string {
	var line object
	if s.out == nil || json.Unmarshal([]byte(s.current), &line) != nil {
		return s.current
	}
	parts, _ := line["parts"].([]any)
	for _, part := range parts {
		part.(object)["out"] = slices.Contains(s.out, part.(object)["name"].(string))
	}
	body, _ := json.Marshal(line)
	return string(body)
}

func (s *fakeSplitter) take(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var names []string
	err := json.Unmarshal(body, &names)
	s.mu.Lock()
	hangs, refuses, current := s.hangs, s.refuses || s.down, s.current
	s.got = append(s.got, string(body))
	s.mu.Unlock()
	if hangs {
		<-r.Context().Done()
		return
	}
	if err != nil || refuses || slices.ContainsFunc(names, func(name string) bool { return !strings.Contains(current, `"name":"`+name+`"`) }) {
		http.Error(w, "the model has no such part", http.StatusBadRequest)
		return
	}
	s.change(func() { s.out = names })
	w.WriteHeader(http.StatusNoContent)
}
