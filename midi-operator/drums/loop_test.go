package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// numbered has another drum in each bar.
const numbered = "tempo 100\nbar 1\nkick 8...\nbar 2\nsnare 8...\nbar 3\nrim 8...\nbar 4\nclap 8...\n"

// The loop begins at bar 7, and its last bar plays the last one of the pattern.
func TestTheDrumsKeepThePlaceInALoop(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-numbered": numbered})
	loopOf := func(length int) func(bar int) clock.LoopBar {
		return func(bar int) clock.LoopBar {
			if bar < 7 {
				return clock.LoopBar{Bar: bar}
			}
			return clock.LoopBar{Bar: bar, Place: (bar-7)%length + 1, Length: length, Round: (bar - 7) / length}
		}
	}
	cases := []struct {
		name string
		loop func(bar int) clock.LoopBar
		want []string
	}{
		{"four bars", loopOf(4), []string{"0 38", "2400 36", "4800 38", "7200 37", "9600 39", "12000 36", "14400 38"}},
		{"three bars", loopOf(3), []string{"0 38", "2400 36", "4800 38", "7200 36", "9600 38", "12000 37", "14400 39"}},
		{"none", func(bar int) clock.LoopBar { return clock.LoopBar{Bar: bar} }, []string{"0 38", "2400 37", "4800 39", "7200 36", "9600 38", "12000 37", "14400 39"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns)
				for bar := 6; bar <= 12; bar++ {
					r.bar(bar, 4, 4)
					r.ticks(73)
					r.send(c.loop(bar + 1).Message()...)
					r.ticks(23)
				}
				r.close()
				wantList(t, "starts", r.starts(), c.want...)
			})
		})
	}
}
