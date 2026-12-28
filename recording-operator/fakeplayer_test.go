package main

// The player that answers in a test, as recorder/PLAYER.md says. It plays no
// sound, but its runs go on with the clock, so it has every state that a real
// one has: the count-in of a take, the end of a song, and the anchors.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

const (
	fakePlayerAddress = "music.practice-player:8080"

	// The clock of the inputs in the examples.
	fakeClockID     = 52
	fakeClockCookie = 3405691582

	// anchorTime is 32 cycles of 1024 frames at 48000 Hz.
	anchorTime = 32 * 1024 * time.Second / 48000
)

// fakeRequest is a PUT that arrived, or a DELETE, which has no body.
type fakeRequest struct {
	path, body string
	at         time.Time
}

type fakePlayer struct {
	server *apiservertest.Server
	born   time.Time
	// lines are the examples of play-state.jsonl.
	lines []string

	mu      sync.Mutex
	changed chan struct{}
	// example is a line that it says whatever it does. It is empty until a test
	// calls says.
	example string
	// down refuses every connection and ends the open ones.
	down bool
	// got has each PUT in the order in which it arrived, also one that hangs or
	// that is refused.
	got []fakeRequest
	// slow is how long a path takes to act on a PUT, and hangs has the paths that
	// act on it and never answer.
	slow  map[string]time.Duration
	hangs map[string]bool
	// refuses answers a path with this status and changes nothing.
	refuses map[string]int
	// reading is how long the files of a song take. missing is in the state.
	reading time.Duration
	missing []playerMissing
	// sinkGone is the message while the Sink is gone.
	sinkGone string
	// waves answers GET /waves. It is waveOfExample until a test sets another.
	waves http.HandlerFunc
	// sounds has the answer of GET /sounds by the uid of the session. asked has
	// the query of each of these requests.
	sounds map[string]string
	asked  []string

	song    *playerLoad
	readyAt time.Time
	mix     *playerMix

	// run is the last one. from left the return at started. A run is over once
	// ended is set, and endedAt is its last place.
	run      *playerCommand
	from     int64
	started  time.Time
	ended    bool
	endedAt  int64
	anchors  []playerAnchor
	dropouts []playerDropout
}

// newFakePlayer answers when something hands it a request.
func newFakePlayer(t *testing.T) *fakePlayer {
	t.Helper()
	p := &fakePlayer{lines: linesOf(t, "play-state.jsonl"), born: time.Now(), changed: make(chan struct{}), slow: map[string]time.Duration{}, hangs: map[string]bool{}, refuses: map[string]int{}, sounds: map[string]string{}}
	p.waves = p.waveOfExample
	return p
}

// startFakePlayer has a network of its own, so the player is a transport too.
func startFakePlayer(t *testing.T) *fakePlayer {
	t.Helper()
	p := newFakePlayer(t)
	p.server = apiservertest.Start(t, p)
	return p
}

// RoundTrip refuses a connection as a pod does whose program is gone.
func (p *fakePlayer) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	down := p.down
	p.mu.Unlock()
	if down {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return p.server.RoundTrip(r)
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
	p.change(func() { p.example = p.lines[at] })
}

// kill ends the program. It has forgotten everything when revive starts it
// again.
func (p *fakePlayer) kill() {
	p.change(func() {
		p.down, p.song, p.mix, p.run, p.anchors, p.dropouts = true, nil, nil, nil, nil, nil
	})
}

func (p *fakePlayer) revive() { p.change(func() { p.down = false }) }

// cut ends every connection, and the program goes on.
func (p *fakePlayer) cut() {
	p.server.SetDown(true)
	p.server.SetDown(false)
}

// failsBecause takes the Sink away, and an empty message brings it back.
func (p *fakePlayer) failsBecause(message string) {
	p.change(func() {
		p.end(time.Now())
		p.sinkGone = message
	})
}

// drops adds a stretch that nobody heard. One of all layers moves the rest of
// the run on the clock of the inputs by its length, as an underrun does.
func (p *fakePlayer) drops(d playerDropout) {
	p.change(func() {
		p.dropouts = append(p.dropouts, d)
		p.dropouts = p.dropouts[max(len(p.dropouts)-32, 0):]
		if d.Layer == "" {
			p.started = p.started.Add(p.lasts(d.To - d.From))
			p.anchors = append(p.settled(time.Now()), p.anchorAt(d.To))
		}
	})
}

// puts returns the requests to one path, or all of them.
func (p *fakePlayer) puts(path string) []fakeRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(p.got), func(r fakeRequest) bool { return path != "" && r.path != path })
}

// positionAt is the clock of the inputs at a time, at 48000 Hz.
func (p *fakePlayer) positionAt(at time.Time) int64 {
	return 62160000 + int64(math.Round(at.Sub(p.born).Seconds()*48000))
}

// clockOf is what the recorder's state says when a frame of its files was
// captured at a time.
func (p *fakePlayer) clockOf(frame int64, at time.Time) filesClock {
	return filesClock{ID: fakeClockID, Cookie: fakeClockCookie, Position: p.positionAt(at), Frame: frame}
}

func (p *fakePlayer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /state":
		p.serveState(w, r)
	case "GET /waves":
		p.mu.Lock()
		answer := p.waves
		p.mu.Unlock()
		answer(w, r)
	case "GET /sounds":
		p.serveSounds(w, r)
	case "PUT /load", "PUT /mix", "PUT /play", "DELETE /load":
		p.put(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (p *fakePlayer) serveSounds(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.asked = append(p.asked, r.URL.RawQuery)
	slow, refuses, answer := p.slow["/sounds"], p.refuses["/sounds"], p.sounds[r.URL.Query().Get("recording")]
	p.mu.Unlock()
	select {
	case <-time.After(slow):
	case <-r.Context().Done():
		return
	}
	switch {
	case refuses != 0:
		http.Error(w, "the test refuses it", refuses)
	case answer == "":
		http.Error(w, "no such session", http.StatusNotFound)
	default:
		_, _ = fmt.Fprint(w, answer)
	}
}

func (p *fakePlayer) serveState(w http.ResponseWriter, r *http.Request) {
	for {
		p.mu.Lock()
		now := time.Now()
		body, _ := json.Marshal(p.line(now))
		line, changed, down := cmp.Or(p.example, string(body)), p.changed, p.down
		next := p.nextLine(now)
		p.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		_, _ = fmt.Fprintln(w, line)
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(next):
		case <-r.Context().Done():
			return
		}
	}
}

// nextLine is how long the state stays the same. The caller holds the lock.
func (p *fakePlayer) nextLine(now time.Time) time.Duration {
	next := time.Second
	if p.song != nil && now.Before(p.readyAt) {
		next = min(next, p.readyAt.Sub(now))
	}
	if p.runs(now) {
		next = min(next, 50*time.Millisecond)
		places := []int64{}
		if p.run.At != nil {
			places = append(places, *p.run.At)
		}
		if end := p.length(); p.run.Do == playListen && end > 0 {
			places = append(places, end)
		}
		for _, place := range places {
			if until := p.started.Add(p.lasts(place - p.from)).Sub(now); until > 0 {
				next = min(next, until)
			}
		}
	}
	return next
}

// line is the state at a time. The caller holds the lock.
func (p *fakePlayer) line(now time.Time) playerState {
	state := playerState{Now: milliseconds(now.Sub(p.born)), State: playerIdle}
	if p.song != nil {
		state.Song, state.Generation, state.Missing, state.State = p.song.Song, p.song.Generation, p.missing, playerReady
		if now.Before(p.readyAt) {
			state.State = playerLoading
		}
	}
	if p.run != nil {
		at := p.place(now)
		state.Run, state.At, state.Anchors, state.Dropouts = p.run.Run, &at, p.settled(now), slices.Clone(p.dropouts)
		switch {
		case !p.runs(now):
			if state.State == playerReady {
				state.State = playerStopped
			}
		case p.run.Do == playListen:
			state.State = playerListening
		case at >= *p.run.At:
			state.State = playerTaking
		case p.mix != nil && p.mix.Click != nil:
			state.State = playerCountIn
		default:
			state.State = playerLeadIn
		}
	}
	if p.sinkGone != "" {
		state.State, state.Message = playerFailed, p.sinkGone
	}
	return state
}

func (p *fakePlayer) runs(now time.Time) bool {
	return p.run != nil && !p.ended && !(p.run.Do == playListen && p.length() > 0 && p.placeWithoutEnd(now) >= p.length())
}

func (p *fakePlayer) placeWithoutEnd(now time.Time) int64 {
	return p.from + int64(math.Round(now.Sub(p.started).Seconds()*float64(p.song.SampleRate)))
}

func (p *fakePlayer) place(now time.Time) int64 {
	switch {
	case p.ended:
		return p.endedAt
	case !p.runs(now):
		return p.length()
	}
	return p.placeWithoutEnd(now)
}

func (p *fakePlayer) lasts(frames int64) time.Duration {
	return time.Duration(math.Ceil(float64(frames) / float64(p.song.SampleRate) * float64(time.Second)))
}

// length is the end of the last layer.
func (p *fakePlayer) length() int64 {
	end := int64(0)
	for _, layer := range p.song.Layers {
		for _, piece := range layer.Pieces {
			end = max(end, piece.At+piece.Frames)
		}
	}
	return end
}

// end ends the run that plays. The caller holds the lock.
func (p *fakePlayer) end(now time.Time) {
	if p.run != nil && !p.ended {
		p.endedAt = p.place(now)
		p.ended = true
	}
}

// settled are the anchors that the player is sure of.
func (p *fakePlayer) settled(now time.Time) []playerAnchor {
	if now.Sub(p.born) < anchorTime {
		return nil
	}
	return slices.Clone(p.anchors)
}

// anchorAt says where a place of this run is on the clock of the inputs.
func (p *fakePlayer) anchorAt(place int64) playerAnchor {
	return playerAnchor{At: place, ID: fakeClockID, Cookie: fakeClockCookie, Position: p.positionAt(p.started.Add(p.lasts(place - p.from))), Doubt: 0.1}
}

func (p *fakePlayer) put(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.got = append(p.got, fakeRequest{r.URL.Path, string(body), time.Now()})
	slow, hangs, refuses := p.slow[r.URL.Path], p.hangs[r.URL.Path], p.refuses[r.URL.Path]
	p.mu.Unlock()
	select {
	case <-time.After(slow):
	case <-r.Context().Done():
		return
	}
	status, message := refuses, "the test refuses it"
	if refuses == 0 {
		p.change(func() {
			if r.Method == http.MethodDelete {
				p.end(time.Now())
				p.song, p.run, p.anchors, p.dropouts = nil, nil, nil, nil
				status = http.StatusNoContent
				return
			}
			status, message = p.carryOut(r.URL.Path, string(body), time.Now())
		})
	}
	if hangs {
		<-r.Context().Done()
		return
	}
	if status != http.StatusNoContent {
		http.Error(w, message, status)
		return
	}
	w.WriteHeader(status)
}

func (p *fakePlayer) carryOut(path, body string, now time.Time) (int, string) {
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.DisallowUnknownFields()
	switch path {
	case "/load":
		var song playerLoad
		if err := decoder.Decode(&song); err != nil {
			return http.StatusBadRequest, err.Error()
		}
		if wrong := wrongIn(song); wrong != "" {
			return http.StatusBadRequest, wrong
		}
		if p.song != nil && p.song.Song != song.Song {
			p.end(now)
			p.run, p.anchors, p.dropouts = nil, nil, nil
		}
		p.song, p.readyAt = &song, now.Add(p.reading)
	case "/mix":
		var mix playerMix
		if err := decoder.Decode(&mix); err != nil {
			return http.StatusBadRequest, err.Error()
		}
		if click := mix.Click; click != nil && (click.BeatsPerMinute < 40 || click.BeatsPerMinute > 240) {
			return http.StatusBadRequest, fmt.Sprintf("click.beatsPerMinute is %v, and has to be from 40 to 240", click.BeatsPerMinute)
		}
		p.mix = &mix
	default:
		var command playerCommand
		if err := decoder.Decode(&command); err != nil {
			return http.StatusBadRequest, err.Error()
		}
		return p.command(command, now)
	}
	return http.StatusNoContent, ""
}

// wrongIn returns why a song is refused.
func wrongIn(song playerLoad) string {
	known := map[string]bool{}
	for _, each := range song.Recordings {
		known[each.UID] = true
		if slices.Contains(strings.Split(each.Directory, "/"), "..") {
			return fmt.Sprintf("the directory %q leaves the archive", each.Directory)
		}
	}
	for _, layer := range song.Layers {
		end := int64(math.MinInt64)
		for _, piece := range layer.Pieces {
			if !known[piece.Recording] {
				return fmt.Sprintf("a piece of the layer %q names the recording %q, which isn't in recordings", layer.ID, piece.Recording)
			}
			if piece.At < end {
				return fmt.Sprintf("two pieces of the layer %q overlap", layer.ID)
			}
			end = piece.At + piece.Frames
		}
	}
	return ""
}

func (p *fakePlayer) command(c playerCommand, now time.Time) (int, string) {
	plays := p.runs(now)
	taking := plays && p.run.Do == playTake
	starts := c.Do == playListen || c.Do == playTake
	switch {
	case c.Run == "" || c.Do != playStop && c.From == nil || c.Do == playTake && (c.At == nil || *c.At < *c.From) || !starts && c.Do != playJump && c.Do != playStop:
		return http.StatusBadRequest, "the body isn't a command"
	case c.Do == playStop:
		if plays && p.run.Run == c.Run {
			p.end(now)
		}
		return http.StatusNoContent, ""
	case p.sinkGone != "":
		return http.StatusServiceUnavailable, p.sinkGone
	case p.song == nil:
		return http.StatusConflict, "no song is loaded"
	case plays && starts && p.run.Run == c.Run:
		return http.StatusNoContent, ""
	case taking && c.Do != playTake:
		return http.StatusConflict, "a take runs"
	case c.Do == playJump:
		if plays && p.run.Run == c.Run {
			p.from, p.started = *c.From, now
			p.anchors = append(p.anchors, p.anchorAt(*c.From))
		}
		return http.StatusNoContent, ""
	}
	p.run, p.from, p.started, p.ended, p.dropouts = &c, *c.From, now, false, nil
	if p.readyAt.After(now) {
		p.started = p.readyAt
	}
	p.anchors = []playerAnchor{p.anchorAt(*c.From)}
	return http.StatusNoContent, ""
}

// waveOfExample answers with silence, in lines of 100 values.
func (p *fakePlayer) waveOfExample(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	from, _ := strconv.ParseInt(query.Get("from"), 10, 64)
	step, _ := strconv.ParseInt(query.Get("step"), 10, 64)
	count, _ := strconv.Atoi(query.Get("count"))
	if step < 480 || count < 1 || count > 4096 {
		http.Error(w, "step has to be at least 480, and count from 1 to 4096", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	known := p.song != nil && slices.ContainsFunc(p.song.Layers, func(l playerLayer) bool { return l.ID == query.Get("layer") })
	p.mu.Unlock()
	if !known {
		http.Error(w, "no such layer is loaded", http.StatusNotFound)
		return
	}
	for done := 0; done < count; done += 100 {
		_ = json.NewEncoder(w).Encode(playerWaves{Layer: query.Get("layer"), From: from + int64(done)*step, Step: step, Peaks: make([]*float64, min(100, count-done))})
	}
}
