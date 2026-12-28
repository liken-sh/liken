package main

// GET /screen, the stream of pictures for the other container of the pod,
// GET /overview (overview.go), and GET /waves (waves.go).
// It listens only on the pod's loopback address.

import (
	"net/http"
	"sync"
	"time"
)

const (
	screenAddress = "127.0.0.1:8081"

	// stuckReader is how long a client can take nothing before its
	// connection is closed.
	stuckReader = 5 * time.Second
)

// screenServer sends each picture to every client. It never repeats a line
// by itself: the loop of control does that, so the stream goes silent and
// the screen shows Unknown when that loop hangs.
type screenServer struct {
	mu      sync.Mutex
	line    []byte
	changed chan struct{}

	overview *overview
	// waves is nil while nothing plays the layers of a song.
	waves *waves
}

func newScreenServer(o *overview) *screenServer {
	return &screenServer{changed: make(chan struct{}), overview: o}
}

func (s *screenServer) publish(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.line = append(line, '\n')
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *screenServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/screen" && r.URL.Path != "/overview" && (r.URL.Path != "/waves" || s.waves == nil) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/overview":
		s.overview.ServeHTTP(w, r)
		return
	case "/waves":
		s.waves.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	stream := http.NewResponseController(w)
	for {
		s.mu.Lock()
		line, changed := s.line, s.changed
		s.mu.Unlock()
		_ = stream.SetWriteDeadline(time.Now().Add(stuckReader))
		if _, err := w.Write(line); err != nil {
			return
		}
		if stream.Flush() != nil {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}
