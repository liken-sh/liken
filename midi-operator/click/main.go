// The click plays a wood block on each beat of a MIDI clock. It's the
// smallest useful sequencer, and any language that can read and write a
// file can do the same.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// The notes of the General MIDI drum map.
const (
	highWoodBlock = 76
	lowWoodBlock  = 77
)

// silence is how long the clock can send no tick before the click takes it
// for gone. A tick can be half a second late, and is due up to 100 ms after the
// one before it, or later at a tempo below 25 quarter notes a minute.
const silence = 600 * time.Millisecond

// grace is how long the click then looks for ticks that waited while the
// machine was busy. A read whose deadline passed gives no bytes.
const grace = 10 * time.Millisecond

// farewell is how long a write may wait once the program has to end.
const farewell = 500 * time.Millisecond

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "click:", err)
		os.Exit(1)
	}
}

// run opens what the claim gave this container, and plays until ctx ends.
func run(ctx context.Context, env func(string) string) error {
	channel, err := strconv.Atoi(env("MIDI_CHANNEL_OUT"))
	if err != nil || channel < 1 || channel > 16 {
		return fmt.Errorf("MIDI_CHANNEL_OUT is %q, want a MIDI channel from 1 to 16", env("MIDI_CHANNEL_OUT"))
	}
	// One virtual cable can carry both directions, and the two names are
	// then the same.
	from, to := env("MIDI_DEVICE_CLOCK"), env("MIDI_DEVICE_OUT")
	mode := os.O_RDONLY
	if from == to {
		mode = os.O_RDWR
	}
	clock, err := os.OpenFile(from, mode, 0)
	if err != nil {
		return fmt.Errorf("opening the clock in MIDI_DEVICE_CLOCK: %w", err)
	}
	defer clock.Close()
	out := clock
	if from != to {
		if out, err = os.OpenFile(to, os.O_WRONLY, 0); err != nil {
			return fmt.Errorf("opening the output in MIDI_DEVICE_OUT: %w", err)
		}
		defer out.Close()
	}
	return play(ctx, clock, &click{out: out, channel: byte(channel - 1), ticksPerBeat: 24})
}

// A clock is an open MIDI device. A read waits until a byte comes or the
// deadline passes.
type clock interface {
	io.Reader
	SetReadDeadline(time.Time) error
}

// An output is an open MIDI device. A write waits while the device is full.
type output interface {
	io.Writer
	SetWriteDeadline(time.Time) error
}

func play(ctx context.Context, from clock, c *click) (err error) {
	// The end of ctx wakes a read that waits, and soon a write.
	defer context.AfterFunc(ctx, func() {
		c.out.SetWriteDeadline(time.Now().Add(farewell))
		from.SetReadDeadline(time.Now())
	})()
	defer func() {
		if left := c.leave(); err == nil {
			err = left
		}
	}()
	buffer, patience := make([]byte, 256), silence
	for {
		var deadline time.Time // Without a deadline, the read waits forever.
		if c.playing {
			deadline = time.Now().Add(patience)
		}
		if err := from.SetReadDeadline(deadline); err != nil {
			return fmt.Errorf("waiting for the clock: %w", err)
		}
		if ctx.Err() != nil {
			return nil
		}
		n, err := from.Read(buffer)
		for _, b := range buffer[:n] {
			c.receive(b)
		}
		switch {
		case err == nil:
			patience = silence
		case !errors.Is(err, os.ErrDeadlineExceeded):
			return fmt.Errorf("reading the clock: %w", err)
		case patience == silence:
			patience = grace
		default:
			c.stop()
			patience = silence
		}
		if c.err != nil && ctx.Err() == nil {
			return c.err
		}
	}
}

type click struct {
	out     output
	err     error
	sent    []byte
	channel byte // from 0 to 15, as in the messages

	message      []byte // the message that isn't complete yet
	ticksPerBeat int    // from the next bar on: 24 for a quarter note, 12 for an eighth
	everyBeat    bool   // the pattern: every-beat, or count-in
	nextPattern  bool   // the same, from the next bar on

	beat    int  // the ticks in a beat of this bar
	playing bool // between a Bar Marker and Stop
	begins  bool // The next tick begins a bar.
	countIn bool // That bar, or this one, is in the count-in.
	tick    int  // the next tick, counted from the bar's first
	held    byte // the note that sounds, or 0
}

func (c *click) receive(b byte) {
	switch {
	case b == 0xF8: // Timing Clock
		c.timingClock()
	case b == 0xFC: // Stop
		c.stop()
	case b > 0xF8: // Start and others. The Bar Marker says all that we need.
	case b == 0xF7 && !bytes.HasPrefix(c.message, []byte{0xF0}):
		c.message = c.message[:0] // The end of a SysEx cuts another message short.
	case b >= 0x80 && b != 0xF7: // the first byte of a message
		c.message = append(c.message[:0], b)
	case len(c.message) < 16: // the rest of it
		c.message = append(c.message, b)
		c.read(c.message)
	}
}

// read acts on a message once it's complete.
func (c *click) read(m []byte) {
	switch {
	case len(m) == 2 && m[0]&0xF0 == 0xC0: // Program Change, from the next bar on
		if m[1] < 2 {
			c.nextPattern = m[1] == 1
		}
		c.message = m[:1] // The kernel leaves out a first byte that repeats.
	case len(m) < 8 || !bytes.HasPrefix(m, []byte{0xF0, 0x7F}) || m[3] != 3 || m[len(m)-1] != 0xF7:
	case m[4] == 2 || m[4] == 0x42: // Time Signature: F0 7F id 03 02 length beats unit ... F7
		c.ticksPerBeat = max(96>>m[7], 1)
	case m[4] == 1: // Bar Marker: F0 7F id 03 01 low high F7
		bar := int(m[5]) | int(m[6])<<7
		if bar == 0x2000 { // The song stands still.
			c.stop()
			return
		}
		c.begins, c.countIn = true, bar == 0 || bar > 0x2000
	}
}

func (c *click) timingClock() {
	if c.begins {
		c.begins, c.playing, c.tick = false, true, 0
		c.beat, c.everyBeat = c.ticksPerBeat, c.nextPattern
	}
	if !c.playing {
		return
	}
	switch c.tick % c.beat {
	case 0:
		if c.tick == 0 {
			c.strike(highWoodBlock, 112)
		} else {
			c.strike(lowWoodBlock, 88)
		}
	case c.beat / 2:
		c.release()
	}
	c.tick++
}

func (c *click) strike(note, velocity byte) {
	c.release()
	if c.everyBeat || c.countIn {
		c.send(0x90|c.channel, note, velocity)
		c.held = note
	}
}

func (c *click) release() {
	if c.held != 0 {
		c.send(0x80|c.channel, c.held, 0)
		c.held = 0
	}
}

func (c *click) stop() {
	c.release()
	c.playing, c.begins = false, false
}

// leave ends the note, also after a write that failed.
func (c *click) leave() error {
	c.err = nil
	c.out.SetWriteDeadline(time.Now().Add(farewell))
	c.stop()
	return c.err
}

func (c *click) send(message ...byte) {
	c.sent = append(c.sent[:0], message...) // A buffer that stays allocates nothing.
	if _, err := c.out.Write(c.sent); err != nil && c.err == nil {
		c.err = fmt.Errorf("sending a note to the output: %w", err)
	}
}
