package main

import (
	"testing"
	"time"
)

// Somebody strums Am, F, C, and G. When the name of a chord comes, the line keeps the one before it.
func TestTheLineKeepsTheChordBeforeAStrum(t *testing.T) {
	t.Parallel()
	began, feed := time.Unix(1_000_000, 0), &chordFeed{}
	for _, line := range chordsOfStrings(t, "four chords after a silence") {
		now := began.Add(time.Duration(line.Time))
		feed.hear(line, now)
		drawn := feed.take().of("guitar").line(facts{now: now})
		if drawn == nil || now.Sub(began) <= 3*time.Second/2 {
			continue
		}
		if before, last := drawn.Bars[pastOnLine-1], drawn.Bars[pastOnLine]; len(before) == 0 && len(last) > 0 && last[0] != "Am" {
			t.Errorf("%v after the start, the line is %v, without the chord before %s", now.Sub(began), drawn.Bars, last[0])
		}
	}
}
