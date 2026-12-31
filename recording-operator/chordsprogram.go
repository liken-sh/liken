package main

// The chord finder, a program that says which chord of a song sounds now and which one is
// next. It hears the song that somebody plays along to from a phone. It runs in a pod of its
// own (chordspod.go), as the tuner does, and nothing else waits for it.
//
// It listens while somebody reads its state, which control does all the time, and for a while
// after that, so that a control that restarts finds the song as it was.
//
// With the splitter, a player hears the song some seconds after the finder does. So the next
// chord is one that it has heard already. The reader says where the splitter is, because the
// finder has no way to the API server and the address is another one for each pod.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordear"
)

const (
	chordsCommand = "chords"
	healthPath    = "/healthz"

	// chordsPatience is how long the finder goes on listening without a reader.
	chordsPatience = 30 * time.Second

	// songNoticed is how long the phone can have played when the splitter says that a song begins.
	songNoticed = time.Second

	// silentSplitter is how long a splitter that doesn't answer counts as one that plays on.
	silentSplitter = 5 * time.Second
)

// chordsProgram serves GET /state. chordsstate.go has the lines.
type chordsProgram struct {
	wish      tunerWish
	access    audioAccess
	transport http.RoundTripper
	log       func(string)

	// ctx ends the sound, and running waits for that.
	ctx     context.Context
	running sync.WaitGroup

	mu      sync.Mutex
	changed chan struct{}
	readers int
	// stop is nil while the finder doesn't listen, and rest ends that after the last reader.
	stop context.CancelFunc
	rest *time.Timer

	phone phoneSound
	later heardLater

	// splitter is the address of the splitter, and stopSplitter ends the connection.
	splitter     string
	stopSplitter context.CancelFunc
	// direct means that the last thing the splitter said is that people hear the phone itself.
	direct bool
	// starting means that it says that a song is on its way and nobody hears it yet.
	starting bool
	// lostAt is when the splitter went away, and zero while it answers.
	lostAt time.Time

	// model never changes after the start.
	model   chordsModel
	answers stopwatch
	hearing stopwatch

	// said is the last line without its time, and heard what an ear knows.
	said  []byte
	heard chordear.State
}

func newChordsProgram(ctx context.Context, wish tunerWish, access audioAccess, transport http.RoundTripper, log func(string)) *chordsProgram {
	p := &chordsProgram{
		ctx: ctx, wish: wish, access: access, transport: transport, log: log,
		changed: make(chan struct{}), phone: phoneSound{newEar: newSongEar},
	}
	p.loadModel(wish.model)
	return p
}

// serve answers until the program's context ends.
func (p *chordsProgram) serve(listener net.Listener) error {
	server := &http.Server{Handler: p, ReadHeaderTimeout: stuckReader}
	stop := context.AfterFunc(p.ctx, func() { _ = server.Close() })
	defer stop()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	p.running.Wait()
	return nil
}

// ServeHTTP also answers GET /healthz, for the kubelet. That needs the lock that every block of
// the sound has, so a program that is stuck doesn't answer.
func (p *chordsProgram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == healthPath {
		p.mu.Lock()
		defer p.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.URL.Path == modelStatePath {
		sendLines(w, r, p.modelLine)
		return
	}
	if !asksForState(w, r) {
		return
	}
	splitter, err := splitterIn(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.join(splitter)
	defer p.leave()
	sendLines(w, r, p.line)
}

// splitterIn reads the address of the splitter. Only the address of a pod with the port of the
// splitter counts, so that no reader can send the finder anywhere else.
func splitterIn(query url.Values) (string, error) {
	text := query.Get("splitter")
	if text == "" {
		return "", nil
	}
	address, err := netip.ParseAddrPort(text)
	if err != nil || address.Port() != statePort || !address.Addr().IsGlobalUnicast() {
		return "", fmt.Errorf("the splitter is %q, want the IP address of its pod with the port %d", text, statePort)
	}
	return address.String(), nil
}

// join starts the sound for the first reader. The newest reader that names a splitter knows best
// where it is. One that names none can be a person with curl beside control.
func (p *chordsProgram) join(splitter string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.readers++
	if p.rest != nil {
		p.rest.Stop()
		p.rest = nil
	}
	if p.stop == nil {
		ctx, cancel := context.WithCancel(p.ctx)
		p.stop = cancel
		p.running.Go(func() { p.listen(ctx) })
	}
	if splitter != "" {
		p.follow(splitter)
	}
}

func (p *chordsProgram) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readers--; p.readers > 0 {
		return
	}
	p.rest = time.AfterFunc(chordsPatience, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.readers > 0 || p.stop == nil {
			return
		}
		p.stop()
		p.phone.close()
		p.stop, p.phone.songs, p.later = nil, nil, heardLater{}
		p.follow("")
		p.direct, p.starting, p.lostAt, p.phone.late = false, false, time.Time{}, false
	})
}

// listen connects to audio-api again whenever the stream ends, as the tuner does.
func (p *chordsProgram) listen(ctx context.Context) {
	delay, logged := firstTunerWait, ""
	for {
		began := time.Now()
		err := listenTo(ctx, p.access, p.wish, func(format waveFormat, numbers []int) (func([]byte), error) {
			logged = ""
			p.change(ctx, func(now time.Time) { p.phone.open(format, numbers, now) })
			return func(block []byte) { p.hear(ctx, block) }, nil
		})
		if ctx.Err() != nil {
			return
		}
		p.change(ctx, func(time.Time) { p.phone.close() })
		if text := err.Error(); text != logged {
			p.log("listening: " + text)
			logged = text
		}
		if time.Since(began) >= lastTunerWait {
			delay = firstTunerWait
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, lastTunerWait)
	}
}

func (p *chordsProgram) hear(ctx context.Context, block []byte) {
	p.change(ctx, func(now time.Time) {
		if err := p.phone.hear(block, now); err != nil {
			// Only a rate that no interface has can do this.
			p.log("hearing the phone: " + err.Error())
		}
	})
}

// change does something to what the finder knows, and wakes the readers when a line is
// different after it. It does nothing for a connection that has ended.
func (p *chordsProgram) change(ctx context.Context, act func(now time.Time)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	act(now)
	if next := p.state(now).withoutTime(); !bytes.Equal(next, p.said) {
		p.said = next
		close(p.changed)
		p.changed = make(chan struct{})
	}
}

// line returns the state now, and a channel that closes after the next change.
func (p *chordsProgram) line() ([]byte, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	line, _ := json.Marshal(p.state(time.Now()))
	return append(line, '\n'), p.changed
}

// follow connects to a splitter, with the lock held.
func (p *chordsProgram) follow(address string) {
	if address == p.splitter {
		return
	}
	if p.stopSplitter != nil {
		p.stopSplitter()
		p.stopSplitter = nil
		p.lose(time.Now())
	}
	if p.splitter = address; address == "" {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.stopSplitter = cancel
	unanswered := false
	stream := lineStream{program: componentSplitter, transport: p.transport, address: address, path: "/state", silence: backingSilence,
		ended: func() { p.change(ctx, p.lose) },
		failed: func(err error) {
			if !unanswered && ctx.Err() == nil {
				p.log(fmt.Sprintf("the splitter at %s doesn't answer, so nobody knows when a chord is heard: %v", address, err))
				unanswered = true
			}
		}}
	p.running.Go(func() {
		keepFollowing(ctx, stream, func(line []byte) error {
			said, err := readSplitterState(line)
			if err == nil && unanswered {
				p.log(fmt.Sprintf("the splitter at %s answers again", address))
				unanswered = false
			}
			if err == nil {
				p.change(ctx, func(now time.Time) { p.take(said, now) })
			}
			return err
		})
	})
}

func (p *chordsProgram) lose(now time.Time) {
	if p.lostAt.IsZero() {
		p.lostAt = now
	}
}

// take takes what the splitter says about the delay. While the splitter loads its model or
// can't work, people still hear the phone itself when they did before.
func (p *chordsProgram) take(said splitterState, now time.Time) {
	p.lostAt, p.starting = time.Time{}, said.State == backingStarting
	switch {
	case said.State == backingDirect:
		p.direct, p.phone.late = true, false
		p.later.take(0, now)
	case said.Delay != nil:
		p.direct, p.phone.late = false, true
		since := time.Time{}
		if p.starting && p.later.lost() {
			// It has just started itself, or nothing played before.
			since = now.Add(-songNoticed)
		}
		p.later.takeSince(since, time.Duration(*said.Delay*float64(time.Second)), now)
	case p.direct && !said.works():
	default:
		p.direct = false
		p.later.lose(now)
	}
}
