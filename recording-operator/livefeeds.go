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

// noteFeed keeps the notebook of one listener.
type noteFeed struct {
	address string
	stop    context.CancelFunc

	mu   sync.Mutex
	book *notebook
}

func startNotes(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, address string, began time.Time, changed func()) *noteFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &noteFeed{address: address, stop: cancel, book: newNotebook(began)}
	stream := lineStream{transport: transport, address: address, path: "/notes", silence: notesSilence, ended: func() {
		f.mu.Lock()
		f.book.close(time.Now())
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
			f.book.hear(heard, arrival)
			f.mu.Unlock()
			changed()
			return nil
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
