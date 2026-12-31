package main

// GET /state of the programs that the operator's own binary runs in a pod: the
// tuner and the chord finder. linestream.go is the other end.

import (
	"net/http"
	"time"
)

// asksForState answers every other request itself.
func asksForState(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/state" {
		http.NotFound(w, r)
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	return true
}

// sendLines sends the state now, after each change, and in every heartbeat, until
// the reader leaves. line returns it with a channel that closes after the next
// change.
func sendLines(w http.ResponseWriter, r *http.Request, line func() ([]byte, <-chan struct{})) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	stream := http.NewResponseController(w)
	for {
		body, changed := line()
		_ = stream.SetWriteDeadline(time.Now().Add(stuckReader))
		if _, err := w.Write(body); err != nil {
			return
		}
		if stream.Flush() != nil {
			return
		}
		select {
		case <-changed:
		case <-time.After(heartbeat):
		case <-r.Context().Done():
			return
		}
	}
}
