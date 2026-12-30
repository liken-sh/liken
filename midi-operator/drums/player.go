package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"time"
)

const (
	// silence is how long the clock can send no tick before it's taken for
	// gone. The slowest tempo that the drums follow is 5 quarter notes a
	// minute.
	silence = 500 * time.Millisecond

	// grace is how long the drums look for ticks that came in a stall, after
	// the silence is over. A read whose deadline passed gives no bytes, also
	// when some wait.
	grace = 10 * time.Millisecond

	// farewell is how long a write may wait once the program has to end.
	farewell = 500 * time.Millisecond

	// writeSize holds more notes than a beat ever has, so that no write
	// allocates memory while the music plays.
	writeSize = 1024
)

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

// A player plays one pattern at a time on a clock. All of it runs in one
// goroutine.
type player struct {
	out      output
	channel  byte // from 0 to 15, as in the messages
	patterns [129]*pattern
	reader   clockReader

	chosen      *pattern // from the next bar on
	beats, unit int      // the clock's meter

	running  bool // Ticks count, from a bar's first until Stop.
	begins   bool // The next tick begins a bar.
	bar      int  // that bar, or the one that plays
	position int  // the next tick in the bar
	barTicks int

	hits     []hit         // what's left of this bar
	now      time.Time     // when the bytes came that are read now
	lastTick time.Time     // when the last tick came
	interval time.Duration // between the last two ticks
	doubted  bool          // The silence is over, and the last look for ticks isn't.

	ticks uint64      // all ticks so far
	ends  [128]uint64 // the tick at which each note ends, or 0 for one that doesn't sound

	buffer []byte // what the next write sends
	err    error

	announced announcement
}

// newPlayer starts with the pattern that has the lowest program.
func newPlayer(out output, channel int, patterns []pattern) *player {
	p := &player{
		out: out, channel: byte(channel - 1), beats: 4, unit: 4,
		chosen: &patterns[0], buffer: make([]byte, 0, writeSize),
	}
	for i := range patterns {
		p.patterns[patterns[i].program] = &patterns[i]
	}
	return p
}

// play follows the clock until ctx ends, and leaves no note on.
func (p *player) play(ctx context.Context, from clock) (err error) {
	// The end of ctx wakes a read that waits, and soon a write.
	defer context.AfterFunc(ctx, func() {
		p.out.SetWriteDeadline(time.Now().Add(farewell))
		from.SetReadDeadline(time.Now())
	})()
	defer func() {
		if left := p.leave(); err == nil {
			err = left
		}
	}()
	input := make([]byte, 256)
	for {
		if err := from.SetReadDeadline(p.deadline()); err != nil {
			return fmt.Errorf("waiting for the clock: %w", err)
		}
		if ctx.Err() != nil {
			return nil
		}
		n, err := from.Read(input)
		p.now = time.Now()
		for _, b := range input[:n] {
			p.reader.receive(b, p)
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			p.wake()
		} else if err != nil {
			return fmt.Errorf("reading the clock: %w", err)
		}
		if p.err != nil && ctx.Err() == nil {
			return p.err
		}
	}
}

// leave ends every note, also after a write that failed.
func (p *player) leave() error {
	p.err = nil
	p.out.SetWriteDeadline(time.Now().Add(farewell))
	p.stop()
	return p.err
}

// deadline is when something has to happen without a byte from the clock. A
// clock that stands still has none.
func (p *player) deadline() time.Time {
	if !p.running {
		return time.Time{}
	}
	if p.doubted {
		return time.Now().Add(grace)
	}
	if len(p.hits) > 0 && p.hits[0].tick < p.position {
		return p.due(p.hits[0])
	}
	return p.lastTick.Add(silence)
}

// due is when a hit of the last tick sounds, if the next tick takes as long to
// come as the last one did.
func (p *player) due(h hit) time.Time {
	return p.lastTick.Add(p.interval * time.Duration(h.after) >> 16)
}

func (p *player) wake() {
	for len(p.hits) > 0 && p.hits[0].tick < p.position && !p.due(p.hits[0]).After(p.now) {
		p.strike()
	}
	p.write()
	if !p.running || p.now.Sub(p.lastTick) < silence {
		return
	}
	if p.doubted {
		slog.Warn("The clock stopped without a Stop")
		p.stop()
		return
	}
	p.doubted = true
}

func (p *player) tick() {
	p.interval = p.now.Sub(p.lastTick)
	if p.interval >= silence { // The clock stood still.
		p.interval = time.Minute / time.Duration(ticksPerQuarterNote*p.chosen.quarterNotesPerMinute)
	}
	p.lastTick, p.doubted = p.now, false
	p.ticks++
	// The tempo rose, and this tick came before what was left of the last one.
	for len(p.hits) > 0 && p.hits[0].tick < p.position {
		p.strike()
	}
	// A sender that sends no Bar Markers still counts its bars from Start on.
	if p.begins || p.running && p.position == p.barTicks {
		p.beginBar()
	}
	if p.running {
		for len(p.hits) > 0 && p.hits[0].tick == p.position && p.hits[0].after == 0 {
			p.strike()
		}
		p.position++
	}
	// The ends come after the notes, because nobody hears a late one.
	for note, end := range p.ends {
		if end != 0 && end <= p.ticks {
			p.end(byte(note))
		}
	}
	p.write()
	if p.position == 1 {
		p.announce()
	}
}

func (p *player) beginBar() {
	if !p.begins {
		p.bar++
	}
	p.running, p.begins, p.position = true, false, 0
	p.barTicks = 0
	if p.unit > 0 {
		p.barTicks = 4 * ticksPerQuarterNote * p.beats / p.unit
	}
	p.hits = nil
	if p.bar >= 1 && p.fits() {
		// The number of the bar says where in the pattern it is, so everybody
		// plays a fill at the same place, also after a late start.
		p.hits = p.chosen.bars[(p.bar-1)%len(p.chosen.bars)]
	}
}

func (p *player) fits() bool { return p.chosen.beats == p.beats && p.chosen.unit == p.unit }

// strike plays the next hit.
func (p *player) strike() {
	h := p.hits[0]
	p.hits = p.hits[1:]
	if p.ends[h.note] != 0 {
		p.end(h.note)
	}
	p.buffer = append(p.buffer, 0x90|p.channel, h.note, h.velocity)
	p.ends[h.note] = p.ticks + uint64(h.length)
}

func (p *player) end(note byte) {
	p.buffer = append(p.buffer, 0x80|p.channel, note, 0)
	p.ends[note] = 0
}

func (p *player) write() {
	if len(p.buffer) == 0 {
		return
	}
	if _, err := p.out.Write(p.buffer); err != nil && p.err == nil {
		p.err = fmt.Errorf("sending notes to the output: %w", err)
	}
	p.buffer = p.buffer[:0]
}

// stop ends every note and waits for the next Bar Marker or Start.
func (p *player) stop() {
	p.running, p.begins, p.doubted, p.hits = false, false, false, nil
	for note, end := range p.ends {
		if end != 0 {
			p.end(byte(note))
		}
	}
	p.write()
}

func (p *player) start() { p.begins, p.bar = true, 1 }

func (p *player) barMarker(bar int) {
	switch {
	case bar == notRunning:
		p.stop()
		return
	case bar != barUnknown:
		p.bar = bar
	case !p.running:
		p.bar = 1
	default:
		p.bar++
	}
	p.begins = true
}

func (p *player) meter(beats, unit int) { p.beats, p.unit = beats, unit }

// program chooses the pattern from the next bar on. Like any instrument, the
// drums ignore a number that has no pattern.
func (p *player) program(number int) {
	if chosen := p.patterns[number]; chosen != nil {
		p.chosen = chosen
	}
}

// An announcement is what the log says that plays.
type announcement struct {
	pattern     *pattern
	beats, unit int
}

// announce logs what plays, once for each change.
func (p *player) announce() {
	news := announcement{p.chosen, p.beats, p.unit}
	if news == p.announced {
		return
	}
	p.announced = news
	line := "Playing"
	if !p.fits() {
		line = "Silent, because the pattern has another meter than the clock"
	}
	slog.Info(line, "pattern", path.Join(p.chosen.style, p.chosen.name), "program", p.chosen.program,
		"patternMeter", fmt.Sprintf("%d/%d", p.chosen.beats, p.chosen.unit),
		"clockMeter", fmt.Sprintf("%d/%d", p.beats, p.unit))
}
