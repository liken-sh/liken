package main

import "time"

// clock gives the time of the events of a copy, in milliseconds since the
// Unix epoch. Two readings are never the same and none goes back, so the
// begin of a comparison says which requests came before it.
type clock struct {
	at    time.Time // the last reading, with the monotonic clock of Go
	last  int64
	drift time.Duration // how far the wall clock was set back
}

func (c *clock) now() int64 {
	at := time.Now()
	if !c.at.IsZero() {
		// Round(0) drops the monotonic clock, so this compares the wall.
		wall, real := at.Round(0).Sub(c.at.Round(0)), at.Sub(c.at)
		if wall < real {
			c.drift += real - wall
		} else {
			c.drift = max(0, c.drift-(wall-real))
		}
	}
	c.at = at
	c.last = max(c.last+1, at.Add(c.drift).UnixMilli())
	return c.last
}

func millis(at int64) time.Time { return time.UnixMilli(at) }
