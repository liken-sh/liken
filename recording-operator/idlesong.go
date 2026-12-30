package main

// A Recording of a song that nobody closed. It would fill the disk, so it ends
// after half an hour without a sign of anybody.

import "time"

const (
	// songForgotten is how long a room can be empty.
	songForgotten = 30 * time.Minute

	// stopAgain is the wait after a stop that failed.
	stopAgain = time.Minute

	// somebodyThere is in dBFS. A sound from there on is a person.
	somebodyThere = -45.0
)

type idleSong struct {
	since time.Time
	// ended is the Recording that got its end already.
	ended string
}

func (i *idleSong) used(now time.Time) { i.since = now }

// endIdle ends the forgotten Recording of a song. It counts from the last key,
// the last take, and the last sound. While nobody knows the levels, somebody can
// be playing, so that time doesn't count either. A Sequencer is nobody (sequencersound.go).
// A Recording without a song never ends here.
func (p *pages) endIdle(f facts, levels []heardLevel) {
	held := f.room.shown
	sound := !f.levelsKnown()
	for _, level := range levels {
		sound = sound || level.peak >= somebodyThere && !f.clock.isBySequencer(level.name)
	}
	taking := p.song != nil && (p.song.taking() || p.song.pending != nil)
	if held == nil || !held.Active() || held.Spec.Song == "" || sound || taking || p.idle.since.IsZero() {
		p.idle.used(f.now)
		return
	}
	if f.now.Sub(p.idle.since) < songForgotten || p.idle.ended == held.Metadata.UID {
		return
	}
	p.idle.ended = held.Metadata.UID
	p.ended = held.Metadata.UID
	p.do(stopRecording{Name: held.Metadata.Name, UID: held.Metadata.UID})
	p.complain(f, "Recording stopped after 30 minutes without playing")
}
