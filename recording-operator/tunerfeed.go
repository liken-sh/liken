package main

// The connection of control for the tuner. It stays open all the time, also
// during a session, and connects again when it ends. The loop of control only
// ever takes the last result, so nothing that happens here can delay a press
// or a state.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	tunerStarting  = "starting"
	tunerListening = "listening"
	tunerFailed    = "failed"

	// answerPatience is how long the answer to a request can take. audio-api
	// gives the machine of the interface 10 seconds.
	answerPatience = 12 * time.Second

	// soundSilence is how long an open stream can send nothing. A Source sends
	// samples all the time, also in a quiet room.
	soundSilence = 5 * time.Second

	// The wait before the tuner connects again. Nothing tells it when
	// audio-api works again, and each stream leaves an Event on the Source.
	firstTunerWait = time.Second
	lastTunerWait  = time.Minute

	// fastest is how many times faster than the sound itself a stream can be
	// read. That is enough to catch up after a stall. A stream that sends
	// more has to wait, and can't take the processor from a session.
	fastest = 4
)

// tunerWish is the sound that the tuner wants. The channels are all of one
// Source.
type tunerWish struct {
	source string
	// from is what a person calls the interface.
	from     string
	channels []studio.WiredChannel
}

func (w tunerWish) equal(other tunerWish) bool {
	return w.source == other.source && w.from == other.from && slices.Equal(w.channels, other.channels)
}

// tunerFeed follows the pitch of the channels of one Source.
type tunerFeed struct {
	wish    tunerWish
	access  audioAccess
	changed func()
	log     func(string)
	stop    context.CancelFunc

	mu   sync.Mutex
	last tuned
}

// tuned is what a feed heard last.
type tuned struct {
	state, message string
	// pitches has the pitch of each channel of the wish in hertz, zero for
	// one without any, and at is when they came.
	pitches []float64
	at      time.Time
	// playedAt is when somebody last held a note.
	playedAt time.Time
}

func startTuner(ctx context.Context, running *sync.WaitGroup, access audioAccess, wish tunerWish, changed func(), log func(string)) *tunerFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &tunerFeed{wish: wish, access: access, changed: changed, log: log, stop: cancel, last: tuned{state: tunerStarting}}
	running.Go(func() { f.follow(ctx) })
	return f
}

func (f *tunerFeed) take() tuned {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *tunerFeed) change(act func(*tuned)) {
	f.mu.Lock()
	act(&f.last)
	f.mu.Unlock()
	f.changed()
}

// follow connects again whenever the stream ends.
func (f *tunerFeed) follow(ctx context.Context) {
	wished, delay, logged := time.Now(), firstTunerWait, ""
	for {
		began := time.Now()
		err := f.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		if text := err.Error(); text != logged {
			f.log("listening for the tuner: " + text)
			logged = text
		}
		f.change(func(last *tuned) {
			last.pitches = nil
			if last.state == tunerListening || errors.Is(err, errNoAccess) && time.Since(wished) < tunerPatience {
				// Most streams that end can be opened again at once, and the
				// operator needs a moment to give access to a new Source.
				last.state, last.message = tunerStarting, ""
				return
			}
			last.state, last.message = tunerFailed, fmt.Sprintf("The tuner can't hear %s, because %s", f.wish.from, reasonOf(err))
		})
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

// listen follows one stream until it ends, and returns why it ended.
func (f *tunerFeed) listen(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silent := errors.New("audio-api sent nothing for too long")
	watchdog := time.AfterFunc(answerPatience, func() { cancel(silent) })
	defer watchdog.Stop()

	stream, err := f.access.open(ctx, f.wish.source)
	if err != nil {
		return cause(ctx, err)
	}
	defer func() { _ = stream.Close() }()
	watchdog.Reset(soundSilence)
	format, err := readWaveHeader(stream)
	if err != nil {
		if errors.Is(context.Cause(ctx), silent) {
			return unheard{"no sound arrives from it", silent}
		}
		return unheard{"audio-api sent something that isn't its sound", cause(ctx, err)}
	}
	var numbers []int
	for _, channel := range f.wish.channels {
		if channel.Number < 1 || channel.Number > format.channels {
			return unheard{fmt.Sprintf("it has %d channels, and the Studio names the channel %d", format.channels, channel.Number),
				fmt.Errorf("the Source %s has %d channels, and %s is number %d", f.wish.source, format.channels, channel.Name, channel.Number)}
		}
		numbers = append(numbers, channel.Number)
	}
	ear := newTunerEar(format, numbers)
	block := make([]byte, format.bytesOf(format.rate/blocksPerSecond))
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		if _, err := io.ReadFull(stream, block); err != nil {
			if errors.Is(context.Cause(ctx), silent) {
				return unheard{"no sound arrives from it", silent}
			}
			return fmt.Errorf("reading the sound of the Source %s: %w", f.wish.source, cause(ctx, err))
		}
		watchdog.Reset(soundSilence)
		select {
		case <-pause.C:
		case <-ctx.Done():
			return ctx.Err()
		}
		pause.Reset(time.Second / blocksPerSecond / fastest)
		f.hear(ear.hear(block))
	}
}

// hear keeps the result of one block. The loop needs to know only when
// something changes.
func (f *tunerFeed) hear(pitches []float64, plays bool) {
	now, before := time.Now(), f.take()
	next := tuned{state: tunerListening, pitches: pitches, at: now, playedAt: before.playedAt}
	if plays {
		next.playedAt = now
	}
	f.mu.Lock()
	f.last = next
	f.mu.Unlock()
	if before.state != next.state || !slices.Equal(before.pitches, pitches) {
		f.changed()
	}
}
