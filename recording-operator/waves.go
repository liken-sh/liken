package main

// GET /waves, the wave of a layer on the screen. The player computes it, and
// the answer passes through line by line, because a line comes as soon as the
// player has read that far (recorder/PLAYER.md, GET /waves).

import (
	"bufio"
	"context"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	// wavesAtOnce is how many waves the screen gets at the same time. The
	// player reads the files for each of them, beside the layers that it plays.
	wavesAtOnce = 4

	// wavesSilence is how long the player can take for the next line. A share
	// can stall for seconds.
	wavesSilence = 30 * time.Second

	// maxWaveLine has room for the 4096 values that one request can have.
	maxWaveLine = 256 * 1024
)

// waves answers for the player and the rows that the loop of control shows.
type waves struct {
	transport http.RoundTripper
	// slots has a value for each answer that is under way.
	slots chan struct{}

	mu      sync.Mutex
	address string
	layers  map[string]string
}

func newWaves(transport http.RoundTripper) *waves {
	return &waves{transport: transport, slots: make(chan struct{}, wavesAtOnce)}
}

// show sets the address of the player, which is empty without one, and the
// layer of each wave that a row names.
func (v *waves) show(address string, layers map[string]string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.address, v.layers = address, maps.Clone(layers)
}

func (v *waves) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	asked := r.URL.Query()
	v.mu.Lock()
	address, layer := v.address, v.layers[asked.Get("wave")]
	v.mu.Unlock()
	if layer == "" {
		http.NotFound(w, r)
		return
	}
	if address == "" {
		http.Error(w, "the song has no player", http.StatusServiceUnavailable)
		return
	}
	select {
	case v.slots <- struct{}{}:
		defer func() { <-v.slots }()
	default:
		http.Error(w, "too many waves at the same time", http.StatusServiceUnavailable)
		return
	}

	// The context ends when the screen goes away, and the player then stops
	// reading files for it.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watchdog := time.AfterFunc(wavesSilence, cancel)
	defer watchdog.Stop()
	query := url.Values{"layer": {layer}, "from": {asked.Get("from")}, "step": {asked.Get("step")}, "count": {asked.Get("count")}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/waves?"+query.Encode(), nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	response, err := v.transport.RoundTrip(request)
	if err != nil {
		http.Error(w, "the player doesn't answer: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		passRefusal(w, response)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	stream := http.NewResponseController(w)
	// The screen can show that the wave is on its way.
	_ = stream.Flush()
	lines := bufio.NewReaderSize(response.Body, maxWaveLine)
	for {
		line, err := lines.ReadSlice('\n')
		if err == io.EOF && len(line) == 0 {
			return
		}
		if err != nil {
			// The screen must not take a part for the whole wave.
			panic(http.ErrAbortHandler)
		}
		watchdog.Reset(wavesSilence)
		_ = stream.SetWriteDeadline(time.Now().Add(stuckReader))
		if _, err := w.Write(line); err != nil || stream.Flush() != nil {
			return
		}
	}
}

// passRefusal hands on that the request is wrong. The screen asks again after any
// other status. A layer that the player doesn't know is one that it hasn't loaded yet,
// because a row names it.
func passRefusal(w http.ResponseWriter, response *http.Response) {
	status := http.StatusServiceUnavailable
	if response.StatusCode == http.StatusBadRequest {
		status = response.StatusCode
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.Copy(w, io.LimitReader(response.Body, 512))
}
