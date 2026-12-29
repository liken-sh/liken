package main

// The splitter that answers in a test. It sends the lines of
// splitter/testdata/state.jsonl, and takes the parts and the mode as
// splitter/README.md says.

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
	backingLineDirect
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
	// direct is the last mode that it accepted since its start.
	direct bool
	// got has the body of each PUT of the parts that it answered or that hangs,
	// and asked every PUT with its path.
	got, asked []string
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

// puts returns the body of every PUT of the parts.
func (s *fakeSplitter) puts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

// orders returns every PUT with its path, in their order.
func (s *fakeSplitter) orders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

func (s *fakeSplitter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /state":
		s.serveState(w, r)
	case "PUT /without":
		s.take(w, r)
	case "PUT /direct":
		s.rest(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *fakeSplitter) serveState(w http.ResponseWriter, r *http.Request) {
	for {
		s.mu.Lock()
		line, changed, down := s.line(), s.changed, s.down
		if down {
			s.out, s.direct = nil, false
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

// line returns the current line with the parts that are out, or the one of a
// splitter that rests.
func (s *fakeSplitter) line() string {
	var line object
	if s.out == nil && !s.direct || json.Unmarshal([]byte(s.current), &line) != nil {
		return s.current
	}
	parts, _ := line["parts"].([]any)
	for _, part := range parts {
		if s.out != nil {
			part.(object)["out"] = slices.Contains(s.out, part.(object)["name"].(string))
		}
		if s.direct {
			part.(object)["peak"] = nil
		}
	}
	if s.direct && line["state"] != backingLoading && line["state"] != backingFailed {
		// The song is what arrives from the phone now, and stays.
		line["state"], line["delay"], line["heard"] = backingDirect, nil, object{"left": nil, "right": nil}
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
	s.got, s.asked = append(s.got, string(body)), append(s.asked, "/without "+string(body))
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

func (s *fakeSplitter) rest(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var direct bool
	err := json.Unmarshal(body, &direct)
	s.mu.Lock()
	hangs, refuses := s.hangs, s.refuses || s.down
	s.asked = append(s.asked, "/direct "+string(body))
	s.mu.Unlock()
	if hangs {
		<-r.Context().Done()
		return
	}
	if err != nil || refuses {
		http.Error(w, "the body isn't true or false", http.StatusBadRequest)
		return
	}
	s.change(func() { s.direct = direct })
	w.WriteHeader(http.StatusNoContent)
}
