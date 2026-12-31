package main

// The tuner's connection to audio-api. It stays open for as long as somebody
// reads the tuner's state (tunerprogram.go), and connects again when it ends.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

const (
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

// tunerSound follows the pitch of the channels of one Source.
type tunerSound struct {
	wish    tunerWish
	access  audioAccess
	changed func()
	log     func(string)
	stop    context.CancelFunc

	mu   sync.Mutex
	last heardSound
}

// heardSound is what the tuner heard last.
type heardSound struct {
	state, message string
	// pitches has the pitch of each channel of the wish in hertz, zero for
	// one without any. plays means that somebody held a note, and at is when
	// both were true.
	pitches []float64
	plays   bool
	at      time.Time
	// several has true for a channel whose pitch is the one of a chord.
	several []bool
}

func startSound(ctx context.Context, running *sync.WaitGroup, access audioAccess, wish tunerWish, changed func(), log func(string)) *tunerSound {
	ctx, cancel := context.WithCancel(ctx)
	f := &tunerSound{wish: wish, access: access, changed: changed, log: log, stop: cancel, last: heardSound{state: tunerStarting}}
	running.Go(func() { f.follow(ctx) })
	return f
}

func (f *tunerSound) take() heardSound {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *tunerSound) change(act func(*heardSound)) {
	f.mu.Lock()
	act(&f.last)
	f.mu.Unlock()
	f.changed()
}

// follow connects again whenever the stream ends.
func (f *tunerSound) follow(ctx context.Context) {
	wished, delay, logged := time.Now(), firstTunerWait, ""
	for {
		began := time.Now()
		err := f.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		if text := err.Error(); text != logged {
			f.log("listening: " + text)
			logged = text
		}
		f.change(func(last *heardSound) {
			last.pitches, last.plays = nil, false
			if last.state == tunerListening || errors.Is(err, errNoAccess) && time.Since(wished) < tunerPatience {
				// Most streams that end can be opened again at once, and the
				// operator needs a moment to give access to a new Source.
				last.state, last.message = tunerStarting, ""
				return
			}
			last.state, last.message = tunerFailed, reasonOf(err)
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
func (f *tunerSound) listen(ctx context.Context) error {
	return listenTo(ctx, f.access, f.wish, func(format waveFormat, numbers []int) (func([]byte), error) {
		ear := newTunerEar(format, numbers)
		return func(block []byte) {
			pitches, plays := ear.hear(block)
			f.hear(heardSound{pitches: pitches, plays: plays, several: ear.several()})
		}, nil
	})
}

// listenTo follows one stream of the sound of a wish until it ends, and returns why it
// ended. begin gets the numbers of the channels, and returns what takes each block of the
// sound.
func listenTo(ctx context.Context, access audioAccess, wish tunerWish, begin func(waveFormat, []int) (func([]byte), error)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silent := errors.New("audio-api sent nothing for too long")
	watchdog := time.AfterFunc(answerPatience, func() { cancel(silent) })
	defer watchdog.Stop()

	stream, err := access.open(ctx, wish.source)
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
	for _, channel := range wish.heard() {
		if channel.Number < 1 || channel.Number > format.channels {
			return unheard{fmt.Sprintf("it has %d channels, and the Studio names the channel %d", format.channels, channel.Number),
				fmt.Errorf("the Source %s has %d channels, and %s is number %d", wish.source, format.channels, channel.Name, channel.Number)}
		}
		numbers = append(numbers, channel.Number)
	}
	hear, err := begin(format, numbers)
	if err != nil {
		return err
	}
	block := make([]byte, format.bytesOf(format.rate/blocksPerSecond))
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		if _, err := io.ReadFull(stream, block); err != nil {
			if errors.Is(context.Cause(ctx), silent) {
				return unheard{"no sound arrives from it", silent}
			}
			return fmt.Errorf("reading the sound of the Source %s: %w", wish.source, cause(ctx, err))
		}
		watchdog.Reset(soundSilence)
		select {
		case <-pause.C:
		case <-ctx.Done():
			return ctx.Err()
		}
		pause.Reset(time.Second / blocksPerSecond / fastest)
		hear(block)
	}
}

// hear keeps the result of one block. While somebody plays, each block is
// news, because a reader has to know that the pitch is still there.
func (f *tunerSound) hear(next heardSound) {
	before := f.take()
	next.state, next.at = tunerListening, time.Now()
	f.mu.Lock()
	f.last = next
	f.mu.Unlock()
	sounds := func(hertz float64) bool { return hertz > 0 }
	if before.state != next.state || slices.ContainsFunc(before.pitches, sounds) || slices.ContainsFunc(next.pitches, sounds) {
		f.changed()
	}
}
