package main

import (
	"cmp"
	"time"
)

// remoteClock translates the times of another machine's program to the
// clock of this one.
//
// Each line of the program has its own time. The difference between that
// and the line's arrival is the offset of the two clocks and the delay of
// the line. The delay is never negative, so the smallest difference is the
// closest one. Two clocks also drift apart, by up to a few milliseconds a
// minute, so a difference counts only for a while.
type remoteClock struct {
	// The smallest differences of the present window and of the one before.
	now, before *time.Duration
	started     time.Time

	// window is how long a difference counts, and clockWindow when it's zero.
	window time.Duration
}

const clockWindow = 30 * time.Second

// hear takes a line's own time and its arrival, both since some moment of
// their clocks.
func (c *remoteClock) hear(remote, arrival time.Duration, at time.Time) {
	if c.now == nil || at.Sub(c.started) >= cmp.Or(c.window, clockWindow) {
		c.before, c.now, c.started = c.now, nil, at
	}
	if offset := arrival - remote; c.now == nil || offset < *c.now {
		c.now = &offset
	}
}

// local returns a time of the other program on this clock.
func (c *remoteClock) local(remote time.Duration) time.Duration {
	offset := time.Duration(0)
	if c.now != nil {
		offset = *c.now
	}
	if c.before != nil {
		offset = min(offset, *c.before)
	}
	return remote + offset
}
