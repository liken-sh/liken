package main

// The connections of control for the live view: the meters of a mixer, and
// the notes of the listener. The mixer is asked again and again for its
// meters, because its protocol ends a subscription after 10 seconds.
//
// stop doesn't wait, because the loop of control calls it, and a press must
// not wait for a network.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/studio-operator/behringer"
)

type dialer func(ctx context.Context, network, address string) (net.Conn, error)

// meterFeed has the levels of every input of one mixer.
type meterFeed struct {
	address string
	stop    context.CancelFunc

	mu      sync.Mutex
	levels  loudness
	heardAt time.Time
}

func startMeters(ctx context.Context, running *sync.WaitGroup, dial dialer, address string, changed func()) *meterFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &meterFeed{address: address, stop: cancel}
	running.Go(func() {
		behringer.FollowLevels(ctx, dial, address, func(levels []float64, err error) {
			if err != nil {
				// The levels get old by themselves.
				return
			}
			f.mu.Lock()
			f.levels.add(measured(levels, nil))
			f.heardAt = time.Now()
			f.mu.Unlock()
			changed()
		})
	})
	return f
}

// take returns what arrived since the last call, and when.
func (f *meterFeed) take() (loudness, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	taken := f.levels
	f.levels = loudness{}
	return taken, f.heardAt
}

const (
	// notesSilence is how long the listener can say nothing before control
	// connects again. It repeats its line each second.
	notesSilence = 3 * time.Second
)

// noteFeed keeps the notebook of one listener, and reads the pads. wired is nil
// without pads.
type noteFeed struct {
	address string
	wired   *padWiring
	stop    context.CancelFunc

	mu   sync.Mutex
	book *notebook
	pads padReader
}

// startNotes calls hit for each pad that somebody hits. It holds the lock of the
// feed, so hit must return at once.
func startNotes(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, address string, wired *padWiring, began time.Time, hit func(keyPress), changed func()) *noteFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &noteFeed{address: address, wired: wired, stop: cancel, book: newNotebook(began), pads: padReader{wired: wired, began: began}}
	stream := lineStream{transport: transport, address: address, path: "/notes", silence: notesSilence, asks: func() {
		f.mu.Lock()
		f.pads.asks(time.Now())
		f.mu.Unlock()
	}, ended: func() {
		f.mu.Lock()
		f.book.close(time.Now())
		f.pads.ends()
		f.mu.Unlock()
		changed()
	}}
	running.Go(func() {
		keepFollowing(ctx, stream, func(line []byte) error {
			arrival := time.Now()
			var heard heardNotes
			if err := json.Unmarshal(line, &heard); err != nil {
				return err
			}
			f.mu.Lock()
			hits, err := f.pads.hear(&heard, arrival)
			if err == nil {
				f.book.hear(heard, arrival)
			}
			handOn(ctx, hits, hit)
			if f.pads.open != nil {
				time.AfterFunc(settled, func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					handOn(ctx, f.pads.settle(time.Now()), hit)
				})
			}
			f.mu.Unlock()
			changed()
			return err
		})
	})
	return f
}

// read calls act with the notebook, which it must not keep.
func (f *noteFeed) read(act func(*notebook)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	act(f.book)
}

// handOn passes the hits on. A feed that was stopped can still have a line of a room that is
// wired in another way now.
func handOn(ctx context.Context, hits []keyPress, hit func(keyPress)) {
	for _, each := range hits {
		if ctx.Err() == nil {
			hit(each)
		}
	}
}

// padsWork reports whether a hit would count now, and whether one of the pads that begin
// or end something would too.
func (f *noteFeed) padsWork(now time.Time) (works, takesPresses bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pads.works, f.pads.takesPresses(now)
}

// keepMeters starts and stops feeds until there is one for each address.
func (c *control) keepMeters(ctx context.Context, addresses []string, changed func()) {
	for address, feed := range c.meters {
		if !slices.Contains(addresses, address) {
			feed.stop()
			delete(c.meters, address)
			delete(c.metered, address)
		}
	}
	for _, address := range addresses {
		if c.meters[address] == nil {
			c.meters[address] = startMeters(ctx, &c.live, c.dial, address, changed)
			c.metered[address] = &mixerLevels{}
		}
	}
}
