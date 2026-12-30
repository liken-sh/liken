package main

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// A player plays one pattern at a time on a clock. It's the part of the
// follower that it has.
type player struct {
	*clock.Follower
	patterns [129]*pattern
	chosen   *pattern // from the next bar on

	hits []hit       // what's left of this bar
	ends [128]uint64 // the tick at which each note ends, or 0 for one that doesn't sound

	announced announcement
}

// newPlayer starts with the pattern that has the lowest program.
func newPlayer(out clock.Output, channel int, patterns []pattern) *player {
	p := &player{chosen: &patterns[0]}
	p.Follower = clock.Follow(p, out, channel)
	for i := range patterns {
		p.patterns[patterns[i].program] = &patterns[i]
	}
	return p
}

// play follows the clock until ctx ends, and leaves no note on.
func (p *player) play(ctx context.Context, from clock.Input) error { return p.Play(ctx, from) }

// QuarterNotesPerMinute is the tempo that the pattern feels best at.
func (p *player) QuarterNotesPerMinute() int { return p.chosen.quarterNotesPerMinute }

// Due is when the next hit of the last tick sounds.
func (p *player) Due() time.Time {
	if len(p.hits) > 0 && p.hits[0].tick < p.Position {
		return p.At(p.hits[0].after)
	}
	return time.Time{}
}

// Wake plays the hits of the last tick whose time has come.
func (p *player) Wake() {
	for len(p.hits) > 0 && p.hits[0].tick < p.Position && !p.At(p.hits[0].after).After(p.Now) {
		p.strike()
	}
	p.Send()
}

// Overdue plays what was left of the last tick.
func (p *player) Overdue() {
	for len(p.hits) > 0 && p.hits[0].tick < p.Position {
		p.strike()
	}
}

// Bar takes the hits of the bar that begins.
func (p *player) Bar() {
	p.hits = nil
	if p.BarNumber >= 1 && p.fits() {
		// The number of the bar says where in the pattern it is, so everybody
		// plays a fill at the same place, also after a late start.
		p.hits = p.chosen.bars[(p.BarNumber-1)%len(p.chosen.bars)]
	}
}

func (p *player) fits() bool { return p.chosen.beats == p.Beats && p.chosen.unit == p.Unit }

// Tick plays the hits that are exactly on the tick.
func (p *player) Tick() {
	for len(p.hits) > 0 && p.hits[0].tick == p.Position && p.hits[0].after == 0 {
		p.strike()
	}
	// The ends come after the notes, because nobody hears a late one.
	for note, end := range p.ends {
		if end != 0 && end <= p.Ticks {
			p.end(byte(note))
		}
	}
	p.Send()
	if p.Position == 0 {
		p.announce()
	}
}

// strike plays the next hit.
func (p *player) strike() {
	h := p.hits[0]
	p.hits = p.hits[1:]
	if p.ends[h.note] != 0 {
		p.end(h.note)
	}
	p.Begin(h.note, h.velocity)
	p.ends[h.note] = p.Ticks + uint64(h.length)
}

func (p *player) end(note byte) {
	p.End(note)
	p.ends[note] = 0
}

// Stop ends every note.
func (p *player) Stop() {
	p.hits = nil
	for note, end := range p.ends {
		if end != 0 {
			p.end(byte(note))
		}
	}
	p.Send()
}

// Program chooses the pattern from the next bar on. Like any instrument, the
// drums ignore a number that has no pattern.
func (p *player) Program(number int) {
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
	news := announcement{p.chosen, p.Beats, p.Unit}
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
		"clockMeter", fmt.Sprintf("%d/%d", p.Beats, p.Unit))
}
