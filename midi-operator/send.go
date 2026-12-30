package main

// The sender of a MidiClock with spec.internal. It runs in a pod of its
// own, which claims the clock's Destination as any other sender does. So
// it runs on when the operator restarts.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

const sendCommand = "send-clock"

// clockVariable is what the driver sets for the request clock.
const clockVariable = "MIDI_DEVICE_CLOCK"

// runSender sends a clock until ctx ends. The arguments are the tempo and
// the meter.
func runSender(ctx context.Context, arguments []string, path string) error {
	if len(arguments) != 3 {
		return fmt.Errorf("%s has %d arguments, want a tempo, the beats of a bar, and the unit of a beat", sendCommand, len(arguments))
	}
	tempo, err := strconv.ParseFloat(arguments[0], 64)
	beats, failed := strconv.Atoi(arguments[1])
	unit, wrong := strconv.Atoi(arguments[2])
	if err := errors.Join(err, failed, wrong); err != nil {
		return fmt.Errorf("reading the arguments of %s: %w", sendCommand, err)
	}
	if tempo <= 0 || beats < 1 || beats > 127 || unit < 1 || unit > 64 || unit&(unit-1) != 0 {
		return fmt.Errorf("the tempo is %v in %d/%d, want a tempo over 0 and a unit such as 4 or 8", tempo, beats, unit)
	}
	out, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("opening the clock in %s: %w", clockVariable, err)
	}
	return errors.Join(sendClock(ctx, out, tempo, meter{beats, unit}), out.Close())
}

// sendClock writes each message alone, because a program that reads them
// may take each read for one. It repeats the meter and the number of the
// bar right after the last tick of the bar before, so that a late follower
// joins at the next one.
func sendClock(ctx context.Context, out io.Writer, tempo float64, in meter) error {
	begun := time.Now()
	send := func(messages ...[]byte) error {
		for _, message := range messages {
			if _, err := out.Write(message); err != nil {
				return fmt.Errorf("sending the clock: %w", err)
			}
		}
		return nil
	}
	// Bar 1 has no tick before it.
	if err := send(timeSignature(in), barMarker(1), []byte{clockStart}); err != nil {
		return err
	}
	for tick := 0; ; tick++ {
		// Count from the beginning, so that no delay adds up.
		at := begun.Add(time.Duration(float64(tick) * float64(time.Minute) / tempo / ticksPerNote))
		select {
		case <-ctx.Done():
			return send([]byte{clockStop})
		case <-time.After(time.Until(at)):
		}
		if err := send([]byte{timingClock}); err != nil {
			return err
		}
		if played := tick + 1; played%in.ticks() == 0 {
			// A Bar Marker counts to 8191, and then the bars begin again.
			if err := send(timeSignature(in), barMarker(played/in.ticks()%8191+1)); err != nil {
				return err
			}
		}
	}
}
