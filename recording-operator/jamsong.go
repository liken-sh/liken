package main

// A session that somebody played to a clock, as a song with bars. The clock had one
// tempo all the time, so the bars of the whole session follow from one of them.

import (
	"math"
	"slices"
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

// heardTempo returns the entries of a session's clock with their beats where the files
// have the sound of a Sequencer. The clock's own beat is some milliseconds earlier: the
// note leaves on it, and the synthesizer and the mixer take time. Everybody in the room
// played to what they heard.
func heardTempo(clock []recording.TempoChange, delay int64) []recording.TempoChange {
	heard := slices.Clone(clock)
	for index := range heard {
		heard[index].Frame += delay
	}
	return heard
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

// shift is a part of a session's files without a break. later is how much later its
// sound was than its frames say, in frames.
type shift struct{ from, later int64 }

// shiftsOf returns the stretches of the files that belong to the entries of a clock,
// which are where people heard the beats. The first one has no begin.
//
// The clock went on when the interface lost sound, and the bars of the files moved. The
// loss was at some place before the beat of the entry, and nobody knows the exact one.
// The cut is a little before that beat, so the player has faded in when the beat sounds.
func shiftsOf(clock []recording.TempoChange, rate int64) []shift {
	parts := []shift{{from: math.MinInt64}}
	first := clock[0]
	for _, held := range clock[1:] {
		beats := (held.Bar-first.Bar)*first.Beats + held.Beat - first.Beat
		wanted := first.Frame + int64(math.RoundToEven(float64(beats)*float64(rate)*60/first.BeatsPerMinute))
		parts = append(parts, shift{from: held.Frame - 2*early(rate), later: wanted - held.Frame})
	}
	return parts
}

// laterAt returns how much later the sound at a frame was than the frame says.
func laterAt(parts []shift, frame int64) int64 {
	later := int64(0)
	for _, part := range parts {
		if part.from <= frame {
			later = part.later
		}
	}
	return later
}

// takeFrom returns the place of a session's sound in a song that begins at a bar line:
// where the take begins in the files and in the song, and its breaks. The line is where
// the frame would be without a break. The sound at the line can be missing, and the files
// can begin after it. The take then begins after the start of the song.
func takeFrom(parts []shift, line, last int64) recording.Take {
	var take recording.Take
	for index, part := range parts {
		ends := int64(math.MaxInt64)
		if index+1 < len(parts) {
			// The files can have more sound than time passed. The next part then begins
			// at a place in the song that this one has too, and the next one counts.
			next := parts[index+1]
			ends = min(next.from, next.from+next.later-part.later)
		}
		if begin := max(line-part.later, part.from, 0); begin < ends {
			take.From, take.At = begin, begin+part.later-line
			parts = parts[index+1:]
			break
		}
	}
	for _, part := range parts {
		if part.from < last {
			take.Breaks = append(take.Breaks, recording.Break{From: part.from, At: part.from + part.later - line})
		}
	}
	return take
}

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
