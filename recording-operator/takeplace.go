package main

// Where a take is in the files. The player says when a place of the song was
// heard, and the recorder which frame of its files belongs to that moment
// (recorder/PLAYER.md, Where a take belongs).

import (
	"cmp"
	"math"
	"slices"
	"time"
)

const (
	// clockBreak is how far a clock can move before a take becomes two takes.
	clockBreak = time.Millisecond

	// surePlace is the doubt in milliseconds up to which the place of a take is
	// right.
	surePlace = 3.0
)

// placing is what the two programs said during one attempt.
type placing struct {
	anchors []playerAnchor
	// clocks has the first clock of the recorder and each one after a break.
	clocks             []filesClock
	fileRate, songRate int64
	late               time.Duration
	// guess is the last anchor by the time of the lines. It counts while the two
	// programs have no clock in common.
	guess *playerAnchor
}

// stretch is a part of an attempt in which no clock had a break.
type stretch struct{ from, frames, at int64 }

// hearClock keeps a clock of the recorder when it says something new.
func (p *placing) hearClock(next filesClock) {
	if len(p.clocks) > 0 {
		last := p.clocks[len(p.clocks)-1]
		moved := (next.Frame - next.Position) - (last.Frame - last.Position)
		if last.ID == next.ID && last.Cookie == next.Cookie && !breaks(moved, p.fileRate) {
			return
		}
	}
	p.clocks = append(p.clocks, next)
}

func breaks(frames, rate int64) bool {
	return math.Abs(float64(frames)) > clockBreak.Seconds()*float64(rate)
}

// sure reports whether every anchor is good enough for a layer.
func (p *placing) sure() bool {
	return len(p.anchors) > 0 && !slices.ContainsFunc(p.anchors, func(a playerAnchor) bool { return a.Doubt > surePlace })
}

// compared reports whether the last anchor is on the last clock of the recorder.
func (p *placing) compared() bool {
	if len(p.anchors) == 0 || len(p.clocks) == 0 {
		return false
	}
	anchor, files := p.anchors[len(p.anchors)-1], p.clocks[len(p.clocks)-1]
	return anchor.ID == files.ID && anchor.Cookie == files.Cookie
}

// joined returns the anchors without the ones that say nothing new. Of two that
// agree, the one with less doubt counts for both.
func (p *placing) joined() []playerAnchor {
	var out []playerAnchor
	for _, next := range p.anchors {
		if len(out) > 0 {
			last := &out[len(out)-1]
			wanted := last.Position + int64(math.RoundToEven(float64(next.At-last.At)*float64(p.fileRate)/float64(p.songRate)))
			if last.ID == next.ID && last.Cookie == next.Cookie && !breaks(next.Position-wanted, p.fileRate) {
				if next.Doubt < last.Doubt {
					last.Position, last.Doubt = next.Position-(wanted-last.Position), next.Doubt
				}
				continue
			}
		}
		out = append(out, next)
	}
	return out
}

// stretches returns what somebody played between two places of the song. The
// list is empty while the two programs have no clock in common.
func (p *placing) stretches(begin, end int64) []stretch {
	var out []stretch
	anchors := p.joined()
	for index, anchor := range anchors {
		low, high := begin, end
		if index > 0 {
			low = max(low, anchor.At)
		}
		if index+1 < len(anchors) {
			high = min(high, anchors[index+1].At)
		}
		out = append(out, p.under(anchor, low, high)...)
	}
	return out
}

// under returns the stretches that one anchor counts for, one for each clock of
// the recorder.
func (p *placing) under(anchor playerAnchor, low, high int64) []stretch {
	type since struct {
		at    int64
		files filesClock
	}
	var clocks []since
	for _, files := range p.clocks {
		if at, known := anchor.placeOf(files.Frame, files, p.fileRate, p.songRate, p.late); known {
			clocks = append(clocks, since{at, files})
		}
	}
	slices.SortStableFunc(clocks, func(a, b since) int { return cmp.Compare(a.at, b.at) })
	var out []stretch
	for index, clock := range clocks {
		from, to := low, high
		if index > 0 {
			from = max(from, clock.at)
		}
		if index+1 < len(clocks) {
			to = min(to, clocks[index+1].at)
		}
		if from >= to {
			continue
		}
		first, _ := anchor.frameOf(from, clock.files, p.fileRate, p.songRate, p.late)
		last, _ := anchor.frameOf(to, clock.files, p.fileRate, p.songRate, p.late)
		if first < 0 {
			// The Recording began in the middle of the attempt.
			from, _ = anchor.placeOf(0, clock.files, p.fileRate, p.songRate, p.late)
			first = 0
		}
		if last > first {
			out = append(out, stretch{from: first, frames: last - first, at: from})
		}
	}
	return out
}

// anchorByTime returns an anchor for a player that hasn't compared the clocks
// yet. Both programs say when they wrote a line, on one clock of the machine, and
// that is right to within some milliseconds.
func anchorByTime(said playerState, files filesClock, fileRate int64) (playerAnchor, bool) {
	if said.At == nil {
		return playerAnchor{}, false
	}
	later := said.Now*1e6 - float64(files.Nanoseconds)
	return playerAnchor{
		At: *said.At, ID: files.ID, Cookie: files.Cookie, Doubt: 2 * surePlace,
		Position: files.Position + int64(math.RoundToEven(later*float64(fileRate)/1e9)),
	}, true
}
