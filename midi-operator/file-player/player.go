package main

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// A player plays one song at a time on a clock. It's the part of the follower that
// it has.
type player struct {
	*clock.Follower
	shelf *shelf
	drums bool  // It plays on the channel of the drums.
	song  *song // nil until the first file is read

	notes []note      // what's left of this bar
	ends  [128]uint64 // the tick at which each note ends, or 0 for one that doesn't sound
	on    int         // how many notes sound

	unswept bool // A note began since the last All Notes Off.
	delayed bool // It was due in an earlier bar.

	announced announcement
}

func newPlayer(out clock.Output, channel int, from *shelf) *player {
	p := &player{shelf: from, drums: channel == drumChannel+1}
	p.Follower = clock.Follow(p, out, channel)
	return p
}

// QuarterNotesPerMinute is the tempo that the file was written for.
func (p *player) QuarterNotesPerMinute() int {
	if p.song == nil {
		return 120
	}
	return p.song.quarterNotesPerMinute
}

// Due is when the next note of the last tick sounds.
func (p *player) Due() time.Time {
	if p.owes() {
		return p.At(int64(p.notes[0].after))
	}
	return time.Time{}
}

// owes reports whether a note of the last tick is left.
func (p *player) owes() bool { return len(p.notes) > 0 && int(p.notes[0].tick) < p.Position }

// Wake plays the notes of the last tick whose time has come.
func (p *player) Wake() {
	for p.owes() && !p.At(int64(p.notes[0].after)).After(p.Now) {
		p.strike()
	}
	p.Send()
}

// Overdue plays what was left of the last tick.
func (p *player) Overdue() {
	for p.owes() {
		p.strike()
	}
}

// Bar takes the notes of the bar that begins.
func (p *player) Bar() {
	if next := p.shelf.song(p.Beats, p.Unit); next != p.song {
		p.endAll() // A long note of the last song isn't in this one.
		p.song = next
	}
	p.notes, p.delayed = nil, p.unswept
	if p.BarNumber >= 1 && p.fits() {
		p.notes = p.song.bar(p.place())
	}
}

func (p *player) fits() bool {
	return p.song != nil && p.song.beats == p.Beats && p.song.unit == p.Unit
}

// place returns the bar of the song that plays now, from 0. It comes from the clock
// alone, so two Sequencers with one file are always at the same place, also when one
// began late. A chord loop decides it for a file that is no longer than the loop. A
// longer one would go back to its beginning with the loop.
func (p *player) place() int {
	if loop, ok := p.Loop(); ok && p.song.bars() <= loop.Length {
		return loop.PatternBar(p.song.bars())
	}
	return (p.BarNumber - 1) % p.song.bars()
}

// Tick plays the notes that are exactly on the tick.
func (p *player) Tick() {
	for len(p.notes) > 0 && int(p.notes[0].tick) == p.Position && p.notes[0].after == 0 {
		p.strike()
	}
	// The ends come after the notes, because nobody hears a late one.
	for key, end := range p.ends {
		if end != 0 && end <= p.Ticks {
			p.end(byte(key))
		}
	}
	p.sweep()
	p.Send()
	if p.Position == 0 {
		p.announce()
	}
}

// strike plays the next note.
func (p *player) strike() {
	n := p.notes[0]
	p.notes = p.notes[1:]
	if p.ends[n.key] != 0 {
		p.end(n.key)
	}
	p.Begin(n.key, n.velocity)
	p.ends[n.key] = p.Ticks + uint64(n.length)
	p.on++
	p.unswept = true
}

func (p *player) end(key byte) {
	p.End(key)
	p.ends[key] = 0
	p.on--
}

func (p *player) endAll() {
	for key, end := range p.ends {
		if end != 0 {
			p.end(byte(key))
		}
	}
}

// sweep sends All Notes Off in the rest after the last note of a bar, as the bass
// does. A synthesizer that plays one note at a time, with legato, would otherwise be
// silent after one end that got lost on the way. A drum sounds anew each time.
func (p *player) sweep() {
	if p.unswept && !p.drums && p.on == 0 && (p.delayed || len(p.notes) == 0) {
		p.EndAll()
		p.unswept, p.delayed = false, false
	}
}

// Stop ends every note.
func (p *player) Stop() {
	p.notes = nil
	p.endAll()
	p.sweep()
	p.Send()
}

// Program chooses the file from the next bar on.
func (p *player) Program(number int) { p.shelf.choose(number) }

// An announcement is what the log says that plays.
type announcement struct {
	song        *song
	beats, unit int
}

// announce logs what plays, once for each change.
func (p *player) announce() {
	news := announcement{p.song, p.Beats, p.Unit}
	if news == p.announced {
		return
	}
	p.announced = news
	if p.song == nil {
		slog.Info("Silent until there is a MIDI file to play")
		return
	}
	line := "Playing"
	switch {
	case !p.fits():
		line = "Silent, because the file has another meter than the clock"
	case p.song.remark != "":
		line = p.song.remark
	}
	slog.Info(line, "file", p.song.path, "bars", p.song.bars(), "channelsOfTheFile", p.song.channels,
		"fileMeter", fmt.Sprintf("%d/%d", p.song.beats, p.song.unit), "clockMeter", fmt.Sprintf("%d/%d", p.Beats, p.Unit))
}
