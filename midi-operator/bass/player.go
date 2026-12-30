package main

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/midi-operator/clock"
)

const (
	// late is how long after an eighth a chord can come and still count from
	// that eighth. For a chord that somebody rolls up, its first key counts.
	late = 60 * time.Millisecond

	// tooLate is how long after an eighth the bass still corrects its note,
	// when no key of a roll came in the meantime. After that, the next eighth
	// has the chord.
	tooLate = late + settling

	// stray is how short the rest of a note is, at most, that isn't worth a
	// correction after a slow roll.
	stray = 60 * time.Millisecond
)

// A player plays one pattern at a time, on a clock and under a chord. It's the
// part of the follower that it has.
type player struct {
	*clock.Follower
	patterns [129]*pattern
	chosen   *pattern // from the next bar on

	hand   hand
	chord  chord.Chord // since the last eighth
	known  bool        // There is one.
	eighth time.Time   // when that eighth was

	points []point   // what's left of this bar
	sounds bool      // The note below sounds.
	owed   bool      // It doesn't, because nobody had played a chord.
	note   point     // the last note that began
	ends   time.Time // when it does
	key    byte      // its key

	unswept bool // A note began since the last All Notes Off.
	delayed bool // It was due in an earlier bar.

	announced announcement
}

// newPlayer starts with the pattern that has the lowest program. channel and
// chords are from 1 to 16, and chords is 0 for all but the drums' one.
func newPlayer(out clock.Output, channel int, patterns []pattern, keyboard clock.Input, chords int) *player {
	p := &player{chosen: &patterns[0], hand: hand{channel: anyChannel}}
	if chords != 0 {
		p.hand.channel = byte(chords - 1)
	}
	p.Follower = clock.Follow(p, out, channel)
	p.Listen("chords", keyboard, p.hand.receive)
	for i := range patterns {
		p.patterns[patterns[i].program] = &patterns[i]
	}
	return p
}

// play follows the clock until ctx ends, and leaves no note on.
func (p *player) play(ctx context.Context, from clock.Input) error { return p.Play(ctx, from) }

// QuarterNotesPerMinute is the tempo that the pattern feels best at.
func (p *player) QuarterNotesPerMinute() int { return p.chosen.quarterNotesPerMinute }

// Due is when the next point after the last tick is, or when a chord is
// complete that came a little late.
func (p *player) Due() time.Time {
	var due time.Time
	if len(p.points) > 0 && p.points[0].tick < p.Position {
		due = p.At(p.points[0].after)
	}
	if complete := p.hand.complete(); p.correctable(complete) && (due.IsZero() || complete.Before(due)) {
		due = complete
	}
	return due
}

// Wake does what is due by now.
func (p *player) Wake() {
	for len(p.points) > 0 && p.points[0].tick < p.Position && !p.At(p.points[0].after).After(p.Now) {
		p.reach()
	}
	p.correct()
	p.Send()
}

// Overdue reaches what was left of the last tick.
func (p *player) Overdue() {
	for len(p.points) > 0 && p.points[0].tick < p.Position {
		p.reach()
	}
}

// Bar takes the points of the bar that begins. The number of the bar says
// where in the pattern it is, as for the drums.
func (p *player) Bar() {
	p.silence()
	p.points, p.delayed = nil, p.unswept
	if p.BarNumber >= 1 && p.fits() {
		p.points = p.chosen.bars[(p.BarNumber-1)%len(p.chosen.bars)]
	}
}

func (p *player) fits() bool { return p.chosen.beats == p.Beats && p.chosen.unit == p.Unit }

// Tick reaches the points that are exactly on the tick.
func (p *player) Tick() {
	if p.note.end <= p.Position {
		p.silence()
	}
	for len(p.points) > 0 && p.points[0].tick == p.Position && p.points[0].after == 0 {
		p.reach()
	}
	p.correct()
	p.sweep()
	p.Send()
	if p.Position == 0 {
		p.announce()
	}
}

// sweep sends All Notes Off when the last note of the bar has ended. A
// synthesizer that plays one note at a time, with legato, strikes no note anew
// while it takes an earlier one for held. So one end that gets lost on the way
// would silence the bass for good. In the rest after the note, the message
// delays nothing.
func (p *player) sweep() {
	if p.unswept && !p.sounds && (p.delayed || !p.hasNotes()) {
		p.EndAll()
		p.unswept, p.delayed = false, false
	}
}

// hasNotes says whether a note is left in this bar.
func (p *player) hasNotes() bool {
	return slices.ContainsFunc(p.points, func(next point) bool { return next.step != noStep })
}

// reach passes the next point.
func (p *player) reach() {
	next := p.points[0]
	p.points = p.points[1:]
	if next.eighth {
		p.eighth = p.At(next.after)
		p.chord, p.known = p.hand.guess(p.Now)
	}
	if next.step != noStep {
		p.silence()
		p.note, p.ends = next, p.At(int64(next.end-next.tick)<<16)
		p.begin()
	} else if next.eighth {
		p.move()
	}
}

// correctable says whether a chord that is complete then still counts from the
// last eighth.
func (p *player) correctable(complete time.Time) bool {
	return !complete.IsZero() && !p.eighth.IsZero() && p.hand.first.Sub(p.eighth) <= late &&
		(p.Now.Sub(p.eighth) <= tooLate || p.hand.rolls() && p.Now.Sub(complete) <= settling)
}

// correct takes a chord that came a little after its eighth, and plays the
// right note in place of the one that sounds. When that one is nearly over, the
// next step is the first one in the chord.
func (p *player) correct() {
	complete := p.hand.complete()
	if !p.correctable(complete) || p.Now.Before(complete) {
		return
	}
	p.chord, p.known = p.hand.chord(p.Now)
	if p.Now.Sub(p.eighth) > tooLate && p.ends.Sub(p.Now) < stray {
		return
	}
	p.move()
}

// move goes to the note of the same step in the chord. A step that has the
// same note there plays on.
func (p *player) move() {
	if p.owed || p.sounds && p.note.step.key(p.chord) != p.key {
		p.silence()
		p.begin()
	}
}

func (p *player) begin() {
	if p.owed = !p.known; p.owed {
		return
	}
	p.key, p.sounds, p.unswept = p.note.step.key(p.chord), true, true
	p.Begin(p.key, p.note.velocity)
}

func (p *player) silence() {
	if p.sounds {
		p.End(p.key)
	}
	p.sounds, p.owed = false, false
}

// Stop ends the note, and forgets the chord if nobody holds it. A clock that
// stands still can say so more than once.
func (p *player) Stop() {
	p.silence()
	p.points = nil
	p.sweep()
	p.Send()
	if p.Running {
		p.hand.forget()
		p.known, p.eighth = false, time.Time{}
	}
}

// Program chooses the pattern from the next bar on. The bass ignores a number
// that has no pattern.
func (p *player) Program(number int) {
	if chosen := p.patterns[number]; chosen != nil {
		p.chosen = chosen
	}
}

// An announcement is what the log says that plays.
type announcement struct {
	pattern     *pattern
	beats, unit int
	line        string
}

// announce logs what plays, once for each change. It doesn't log the chords.
func (p *player) announce() {
	line := "Playing"
	switch {
	case !p.fits():
		line = "Silent, because the pattern has another meter than the clock"
	case !p.known && p.BarNumber >= 1:
		line = "Silent until somebody plays a chord"
	case !p.known:
		line = "Ready"
	}
	news := announcement{p.chosen, p.Beats, p.Unit, line}
	if news == p.announced {
		return
	}
	p.announced = news
	slog.Info(line, "pattern", path.Join(p.chosen.style, p.chosen.name), "program", p.chosen.program,
		"patternMeter", fmt.Sprintf("%d/%d", p.chosen.beats, p.chosen.unit),
		"clockMeter", fmt.Sprintf("%d/%d", p.Beats, p.Unit))
}
