package main

// The chord finder's stream of the sound of audio-api, from its first byte to its end.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// answerPatience is how long the answer to a request can take. audio-api
	// gives the machine of the interface 10 seconds.
	answerPatience = 12 * time.Second

	// soundSilence is how long an open stream can send nothing. A Source sends
	// samples all the time, also in a quiet room.
	soundSilence = 5 * time.Second

	// The wait before the chord finder connects again. Nothing tells it when
	// audio-api works again, and each stream leaves an Event on the Source.
	firstListenWait = time.Second
	lastListenWait  = time.Minute

	// The sound comes in blocks of 50 ms, which is also how often the screen can
	// get a line.
	blocksPerSecond = 20

	// fastest is how many times faster than the sound itself a stream can be
	// read. That is enough to catch up after a stall. A stream that sends
	// more has to wait, and can't take the processor from a session.
	fastest = 4
)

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
			return silent
		}
		return cause(ctx, err)
	}
	var numbers []int
	for _, channel := range wish.heard() {
		if channel.Number < 1 || channel.Number > format.channels {
			return fmt.Errorf("the Source %s has %d channels, and %s is number %d", wish.source, format.channels, channel.Name, channel.Number)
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
				return silent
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
