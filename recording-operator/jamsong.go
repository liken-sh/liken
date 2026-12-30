package main

// A session that somebody played to a clock, as a song with bars. The clock had one
// tempo all the time, so the bars of the whole session follow from one of them.

import (
	"math"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// clickOf returns the click for the tempo of a session, and nil without one, or for a
// meter that a song can't have.
func clickOf(held *recording.TempoChange) *recording.Click {
	if held == nil || held.BeatsPerMinute < slowestTempo || held.BeatsPerMinute > fastestTempo {
		return nil
	}
	switch [2]int{held.Beats, held.Unit} {
	case [2]int{2, 4}, [2]int{3, 4}, [2]int{4, 4}, [2]int{6, 8}:
		return &recording.Click{BeatsPerMinute: held.BeatsPerMinute, Beats: held.Beats, Unit: held.Unit, CountInBars: 1}
	}
	return nil
}

// heardTempo returns the tempo of a session with its beats where the files have the
// sound of a Sequencer. The clock's own beat is some milliseconds earlier: the note
// leaves on it, and the synthesizer and the mixer take time. Everybody in the room
// played to what they heard.
func heardTempo(held *recording.TempoChange, delay int64) *recording.TempoChange {
	if held == nil {
		return nil
	}
	heard := *held
	heard.Frame += delay
	return &heard
}

// longestTail is how long people can be heard after the clock of a jam stopped, while
// the click of its song still sounds. The bars and the click of a song go on until its
// last layer ends, and somebody who plays on without the clock doesn't follow them.
const longestTail = time.Minute

func endedLongBefore(held *recording.TempoChange, last, rate int64) bool {
	return held.EndFrame != nil && last-*held.EndFrame > int64(longestTail.Seconds())*rate
}

// early is how long before a bar line a sound can begin and still belong to the bar
// after it, in frames. A synthesizer isn't equally fast for each note, so the first hit
// can come just before the line, and the song would begin with an empty bar.
func early(rate int64) int64 { return rate / 200 }

// barBefore returns the last bar line of a session at or before a frame. The lines
// go on in both directions, so it can be before the first frame of the files, and
// before somebody started the clock.
func barBefore(held *recording.TempoChange, frame, rate int64) int64 {
	bar := float64(rate) * 60 / held.BeatsPerMinute * float64(held.Beats)
	line := func(number float64) int64 { return held.Frame + int64(math.RoundToEven(number*bar)) }
	number := math.Floor(float64(frame-held.Frame) / bar)
	if next := line(number + 1); next <= frame {
		return next
	}
	return line(number)
}
