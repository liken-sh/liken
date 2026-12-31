package main

// The connection of control to the tuner. The loop of control only ever takes
// the last result, so nothing that happens here can delay a press or a state.

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	// tunerSilence is how long the tuner can say nothing before control
	// connects again. It sends a line at least each second.
	tunerSilence = 3 * time.Second

	// tunerPace is how long control takes for a few lines (tunerBurst). The tuner
	// sends one in that time, so this is enough to catch up. A tuner that sends
	// more has to wait, and can't take the processor from the keys.
	tunerBurst = 4
	tunerPace  = time.Second / linesPerSecond
)

// tunerFeed follows the tuner at one address.
type tunerFeed struct {
	address string
	wish    tunerWish
	changed func()
	stop    context.CancelFunc

	mu   sync.Mutex
	last tuned
}

// tuned is what the tuner said last.
type tuned struct {
	state, message string
	// pitches has the pitch of each channel of the wish in hertz, zero for
	// one without any, and at is when they came.
	pitches []float64
	at      time.Time
	// several has the channels whose pitch is the one of a chord.
	several map[string]bool
	// playedAt is when somebody last held a note.
	playedAt time.Time
	// answeredAt is when the last line about the wish came.
	answeredAt time.Time
}

func startTuner(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, address string, wish tunerWish, changed func()) *tunerFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &tunerFeed{address: address, wish: wish, changed: changed, stop: cancel, last: tuned{state: tunerStarting}}
	stream := lineStream{program: componentTuner, transport: transport, address: address, path: "/state", silence: tunerSilence, ended: f.lose}
	running.Go(func() {
		keepFollowing(ctx, stream, paced(ctx, func(line []byte) error {
			state, err := readTunerState(line)
			if err != nil {
				return err
			}
			f.hear(state)
			return nil
		}))
	})
	return f
}

// paced slows a program down that sends more lines than it should.
func paced(ctx context.Context, receive func(line []byte) error) func(line []byte) error {
	began, lines := time.Now(), 0
	return func(line []byte) error {
		if time.Since(began) >= tunerPace {
			began, lines = time.Now(), 0
		}
		if lines++; lines > tunerBurst {
			select {
			case <-time.After(time.Until(began.Add(tunerPace))):
			case <-ctx.Done():
				return ctx.Err()
			}
			began, lines = time.Now(), 1
		}
		return receive(line)
	}
}

func (f *tunerFeed) take() tuned {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// lose forgets the pitches, because the connection ended.
func (f *tunerFeed) lose() {
	f.mu.Lock()
	f.last.state, f.last.message, f.last.pitches = tunerStarting, "", nil
	f.mu.Unlock()
	f.changed()
}

// hear keeps a line. The loop needs to know only when something changes.
//
// After an edit of the Studio, the tuner hears the channels of before until its
// pod is replaced. Their pitches could be on the wrong rows, so control
// ignores them.
func (f *tunerFeed) hear(state tunerState) {
	now := time.Now()
	f.mu.Lock()
	before := f.last
	next := tuned{state: tunerStarting, playedAt: before.playedAt, answeredAt: before.answeredAt}
	if state.hears().equal(f.wish) {
		next.state, next.message, next.at, next.answeredAt = state.State, state.Message, now, now
		for _, each := range state.Channels {
			next.pitches = append(next.pitches, each.Hertz)
			if each.Several {
				if next.several == nil {
					next.several = map[string]bool{}
				}
				next.several[each.Name] = true
			}
		}
		if state.Plays {
			next.playedAt = now
		}
	}
	f.last = next
	f.mu.Unlock()
	if before.state != next.state || before.message != next.message || !slices.Equal(before.pitches, next.pitches) {
		f.changed()
	}
}
