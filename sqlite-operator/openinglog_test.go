package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// TestWhatTheLogSaysAboutAnOpening has a copy that links to one peer after the other.
func TestWhatTheLogSaysAboutAnOpening(t *testing.T) {
	var log bytes.Buffer
	l := &live{d: &database{log: slog.New(slog.NewTextHandler(&log, nil))}, wants: &wants{facts: facts{Peers: map[string]bool{"a": true, "b": false}}}, linked: map[string]link{}, opening: opening{at: time.Now()}}
	l.catching = newCatching(l)
	for _, step := range []struct {
		name string
		do   func()
		want string // the new line
	}{
		{"nothing yet", func() {}, ""},
		{"one of two peers", func() { l.linked["a"] = link{} }, ""},
		{"it caught up", func() { l.catching.caught = true }, `msg="The copy caught up with the durable copies" after=0s notLinked=b`},
		{"both peers", func() { l.linked["b"] = link{} }, `msg="Linked the copy to every other node with a copy" after=0s peers=2`},
		{"a loss, and it caught up again", func() { delete(l.linked, "a"); l.linked["a"] = link{} }, ""},
	} {
		log.Reset()
		step.do()
		l.logOpening()
		_, got, _ := strings.Cut(strings.TrimSpace(log.String()), "level=INFO ")
		if got != step.want {
			t.Errorf("%s: got %q, want %q", step.name, got, step.want)
		}
	}
}
