package main

// The levels of the tracks between two lines of the screen. A source sends
// one about every 50 ms, and a line can cover several of them. A person must
// see the highest one, because a clip is often one hit of a drum.

import (
	"math"
	"slices"
)

// loudness is what arrived since the last line of the screen.
type loudness struct {
	peaks []float64
	// squares has the sum of the mean squares, and count has how many there
	// are. An interface that measures itself gives none.
	squares []float64
	count   int
	// shown means that a line had these levels. The next ones replace them.
	// Until then they stay, because a line can come between two levels.
	shown bool
}

// add adds what arrived later.
func (l *loudness) add(later loudness) {
	if later.peaks == nil {
		return
	}
	if l.shown || l.peaks == nil || len(l.peaks) != len(later.peaks) || len(l.squares) != len(later.squares) {
		*l = loudness{peaks: slices.Clone(later.peaks), squares: slices.Clone(later.squares), count: later.count}
		return
	}
	for index, peak := range later.peaks {
		l.peaks[index] = max(l.peaks[index], peak)
	}
	for index, square := range later.squares {
		l.squares[index] += square
	}
	l.count += later.count
}

// measured returns the loudness of one line of a source. rms is in dBFS, and
// can be empty.
func measured(peaks, rms []float64) loudness {
	next := loudness{peaks: slices.Clone(peaks), count: 1}
	if next.peaks == nil {
		next.peaks = []float64{}
	}
	if len(rms) == len(peaks) {
		for _, level := range rms {
			next.squares = append(next.squares, math.Pow(10, level/10))
		}
	}
	return next
}

// rms returns the mean of a track in dBFS, and false when the source gives
// none.
func (l loudness) rms(track int) (float64, bool) {
	if track >= len(l.squares) || l.count == 0 {
		return 0, false
	}
	return tenth(max(10*math.Log10(l.squares[track]/float64(l.count)), silence)), true
}

// silence is the level of a track without any signal. JSON has no number
// for the true one.
const silence = -144.5

// tenth rounds to what a person can see. A smaller change needs no line.
func tenth(level float64) float64 { return math.Round(level*10) / 10 }
