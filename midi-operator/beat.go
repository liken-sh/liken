package main

// What a clock's messages say: whether it runs, how fast, in which meter,
// and where in the bar it is. This file only computes. The node reads the
// messages and acts (clocks.go).

import (
	"math"
	"time"
)

const (
	// clockGone is how late the next tick of a running clock can be before
	// the clock counts as stopped. A sender that stood still for less sends
	// its late ticks, and the conductor of recording-operator has the same
	// limit. The manual tells it to the authors of sequencers. The slowest
	// tempo that it allows is 5 quarter notes a minute.
	clockGone = 500 * time.Millisecond

	// longestTick limits how long the next tick is expected to take, so that
	// the notes of a slow clock don't sound on for much longer after its
	// program was killed.
	longestTick = 100 * time.Millisecond

	// secondLook is how long a clock that seems gone gets before it counts
	// as gone. When this whole program stood still, such as for lack of
	// memory, the ticks of that time are still in the kernel, and the
	// router reads them within a moment.
	secondLook = 10 * time.Millisecond

	// tempoTicks is how many ticks a measurement of the tempo takes: one
	// bar of 4/4. A tick can arrive a few milliseconds late, which is much
	// of a tick and little of a bar. The first one takes a quarter note.
	tempoTicks = 4 * ticksPerNote

	// tempoStep is the precision of the published tempo, and tempoChange
	// how far a measurement must be from it before it's published again.
	// The change is over half a step, so that a tempo between two steps
	// doesn't move the status back and forth.
	tempoStep   = 0.5
	tempoChange = 0.4
)

// beat follows one clock.
type beat struct {
	running bool
	tempo   float64
	meter   meter

	last time.Time // of the last tick, or of the start
	// interval is the time between the last two ticks, up to longestTick.
	interval time.Duration
	// doubted is when the clock first seemed gone, or zero.
	doubted time.Time
	// next is a meter that takes effect at the next bar.
	next meter

	// since and ticks are the measurement of the tempo.
	since    time.Time
	ticks    int
	measured bool // The clock's first quarter note is over.

	begins bool // The next tick is the first of a bar.
	inBar  int  // the ticks of this bar so far, or 0 when no bar began
}

// news is what one message changed.
type news struct {
	changed bool // The status differs.
	bar     bool // The next tick begins a bar.
	middle  bool // The bar is as far from its lines as it gets.
}

func (b *beat) receive(message []byte, at time.Time) news {
	switch {
	case len(message) == 0:
		return news{}
	case message[0] == timingClock:
		return b.tick(at)
	case message[0] == clockStart || message[0] == clockResume:
		return news{changed: b.start(at)}
	case message[0] == clockStop:
		return news{changed: b.stop()}
	}
	if marker, runs := readBar(message); marker {
		if !runs {
			return news{}
		}
		changed := b.next != meter{} && b.next != b.meter
		if changed {
			b.meter = b.next
		}
		b.next, b.begins = meter{}, true
		// A program that starts while the clock runs learns it from here.
		return news{changed: b.start(at) || changed, bar: true}
	}
	read, ok := readMeter(message)
	switch {
	case !ok || read == b.meter:
		return news{}
	case message[4] != 2:
		b.next = read
		return news{}
	}
	b.meter = read
	return news{changed: true}
}

// start returns false for a clock that runs already.
func (b *beat) start(at time.Time) bool {
	if b.running {
		return false
	}
	b.running, b.last, b.interval, b.doubted, b.since, b.measured = true, at, 0, time.Time{}, time.Time{}, false
	return true
}

func (b *beat) stop() bool {
	was := b.running
	b.running, b.begins, b.inBar, b.next = false, false, 0, meter{}
	return was
}

// due returns when to ask next whether the clock is gone.
func (b *beat) due() time.Time {
	if !b.doubted.IsZero() {
		return b.doubted.Add(secondLook)
	}
	return b.last.Add(b.interval + clockGone)
}

// gone stops a clock whose next tick is too late, on the second look.
func (b *beat) gone(now time.Time) bool {
	if !b.running || now.Before(b.due()) {
		return false
	}
	if b.doubted.IsZero() {
		b.doubted = now
		return false
	}
	return b.stop()
}

func (b *beat) tick(at time.Time) news {
	if !b.running {
		// Many machines send ticks all the time, and Start says when to play.
		return news{}
	}
	// A tick that waited in the kernel is old, and it still proves that the
	// clock runs. The caller counts the silence from now.
	b.interval = min(at.Sub(b.last), longestTick)
	b.last, b.doubted = at, time.Time{}
	told := news{changed: b.measure(at)}
	switch {
	case b.begins:
		b.begins, b.inBar = false, 1
	case b.inBar > 0:
		b.inBar++
	}
	told.middle = b.inBar == min(ticksPerNote, b.meter.ticks())/2
	return told
}

// measure returns whether the tempo changed by more than a person hears.
func (b *beat) measure(at time.Time) bool {
	if b.since.IsZero() {
		b.since, b.ticks = at, 0
		return false
	}
	b.ticks++
	if b.ticks < tempoTicks && (b.measured || b.ticks < ticksPerNote) {
		return false
	}
	tempo := float64(b.ticks) / ticksPerNote / at.Sub(b.since).Minutes()
	b.since, b.ticks, b.measured = at, 0, true
	if math.IsInf(tempo, 0) || math.Abs(tempo-b.tempo) <= tempoChange {
		return false
	}
	b.tempo = math.Round(tempo/tempoStep) * tempoStep
	return true
}
