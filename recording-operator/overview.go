package main

// GET /overview, the history of the session on the screen. It is the
// recorder's own document with the name of the session and its markers,
// which only the Recording has. The document grows with the session, so it
// passes through without a stop in memory. With pads, it does so one field at a
// time, because the notes of the pads aren't music.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// overviewTime is how long the recorder has for the whole document.
const overviewTime = 10 * time.Second

type overviewMarker struct {
	Seconds float64 `json:"seconds"`
	Label   string  `json:"label"`
}

// overview answers for the session that the loop of control shows.
type overview struct {
	transport http.RoundTripper

	mu      sync.Mutex
	name    string
	address string
	markers []overviewMarker
	pads    *padWiring
}

// show sets the session, and the pads that somebody hits. r is nil when the screen
// shows none, and pads without any.
func (o *overview) show(r *recording.Recording, state *recorderState, pads *padWiring) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.name, o.address, o.markers, o.pads = "", "", []overviewMarker{}, pads
	if r == nil {
		return
	}
	o.name, o.address = r.Metadata.Name, r.Status.RecorderAddress
	started := r.Status.StartedAt
	if state != nil && state.StartedAt != nil {
		started = state.StartedAt
	}
	for _, marker := range r.Spec.Markers {
		if started != nil {
			o.markers = append(o.markers, overviewMarker{math.Round(max(marker.Time.Sub(*started).Seconds(), 0)*10) / 10, marker.Label})
		}
	}
}

func (o *overview) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	name, address, pads := o.name, o.address, o.pads
	added, err := json.Marshal(struct {
		Session string           `json:"session"`
		Markers []overviewMarker `json:"markers"`
	}{o.name, o.markers})
	o.mu.Unlock()
	if name == "" || err != nil {
		http.NotFound(w, r)
		return
	}
	if address == "" {
		http.Error(w, "the session has no recorder", http.StatusServiceUnavailable)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(overviewTime))
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, fmt.Sprintf("http://%s/overview", address), nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	response, err := o.transport.RoundTrip(request)
	if err != nil {
		http.Error(w, "the recorder doesn't answer: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = response.Body.Close() }()
	document := bufio.NewReader(response.Body)
	opening, err := document.ReadByte()
	if response.StatusCode != http.StatusOK || err != nil || opening != '{' {
		// A recorder of an earlier release has no overview.
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(added[:len(added)-1])
	if next, err := document.Peek(1); err == nil && next[0] != '}' {
		_, _ = w.Write([]byte{','})
	}
	if pads == nil {
		_, err = io.Copy(w, document)
	} else {
		err = copyWithoutPads(w, document, pads)
	}
	if err != nil {
		// The screen must not take half a document for a whole one.
		panic(http.ErrAbortHandler)
	}
}

// copyWithoutPads copies the fields of a document whose opening is already read.
func copyWithoutPads(w io.Writer, document io.Reader, pads *padWiring) error {
	fields := json.NewDecoder(io.MultiReader(strings.NewReader("{"), document))
	if _, err := fields.Token(); err != nil {
		return err
	}
	for between := ""; fields.More(); between = "," {
		name, err := fields.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if name == "instruments" {
			var instruments []historyInstrument
			if err := fields.Decode(&instruments); err != nil {
				return err
			}
			pads.takePast(instruments)
			value, err = json.Marshal(instruments)
		} else {
			err = fields.Decode(&value)
		}
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "%s%q:%s", between, name, value); err != nil {
			return err
		}
	}
	if _, err := fields.Token(); err != nil {
		return err
	}
	_, err := io.WriteString(w, "}")
	return err
}
