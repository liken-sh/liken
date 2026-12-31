package main

// The chord in the tuner's place. An input of the tuner that is also one of the chord finder
// shows a note or a chord, and never takes turns between them. control decides that, because it
// knows both. The chord finder and the tuner don't know each other.

import (
	"slices"
	"time"
)

const (
	// surelyChord is how long a chord has the same name before the place has it.
	surelyChord = 100 * time.Millisecond

	// surelyNote is how long the tuner hears one note before it's no part of a chord. Somebody
	// who turns a peg needs the tuner, so the note wins then. The first string of a slow strum
	// is alone for a shorter time.
	surelyNote = 200 * time.Millisecond

	// noteLeaves is how long after a single note its place takes no chord that began with it. The
	// chord finder also has a name for one string, and between two notes nothing has a pitch.
	noteLeaves = 500 * time.Millisecond

	// strumWaits is how long the pitch of a chord waits for its name. Without one, the tuner
	// shows the pitch, as it does for an input that the chord finder doesn't hear.
	strumWaits = time.Second

	// chordLeaves is how long a name stays as it is while something sounds that nobody can
	// name, and then how long it stays dim. In silence it is dim at once.
	chordLeaves = time.Second

	// chordContact is the age at which a line of the finder says nothing about now. One comes
	// each second.
	chordContact = 2 * time.Second
)

// picturedBeside is a chord in the place of the pitch of a track.
type picturedBeside struct {
	Name string `json:"name"`
	// Over means that the chord ended, or that nobody is sure of it any more.
	Over bool `json:"over,omitempty"`
}

// tunersPlace is what one input has there.
type tunersPlace struct {
	// name is the chord, and empty while the place has a note or nothing. sureAt is when
	// somebody last was sure of it, and soundedAt when something last sounded.
	name              string
	sureAt, soundedAt time.Time

	// note is the last one of the tuner, since when it is the same, and when it last came.
	note              int
	noteSince, noteAt time.Time
	// singleAt is when a note was last there for so long that it's no part of a chord.
	singleAt time.Time
	// strumAt is when the pitch became the one of a chord.
	strumAt time.Time
}

// look takes what the finder and the tuner say now. The note is 0 without one, and several
// means that it is the pitch of a chord. It returns the chord of the place, or that the note
// has it.
func (p *tunersPlace) look(now time.Time, heard songChords, note int, several bool) (name string, over, isNote bool) {
	if !several {
		p.strumAt = time.Time{}
	} else if p.strumAt.IsZero() {
		p.strumAt = now
	}
	if several && now.Sub(p.strumAt) < strumWaits {
		note = 0
	}
	if note != 0 && !several {
		if note != p.note || now.Sub(p.noteAt) > pitchContact {
			p.note, p.noteSince = note, now
		}
		p.noteAt = now
	}
	single := !p.noteAt.IsZero() && now.Sub(p.noteAt) <= pitchContact && p.noteAt.Sub(p.noteSince) >= surelyNote
	sure := heard.now != "" && now.Sub(heard.from) >= surelyChord
	if !heard.from.IsZero() {
		p.soundedAt = now
	}
	newer := heard.from.After(p.singleAt) || now.Sub(p.singleAt) >= noteLeaves
	switch {
	case single:
		p.name, p.singleAt = "", now
	case sure && (several || note == 0 && newer):
		p.name, p.sureAt = heard.now, now
	}
	if p.name == "" {
		return "", false, note != 0
	}
	since := now.Sub(p.sureAt)
	over = p.soundedAt.Before(now) || since >= chordLeaves
	switch {
	case over && note != 0, since >= 2*chordLeaves, now.Sub(p.soundedAt) >= chordLeaves:
		p.name = ""
		return "", false, note != 0
	}
	return p.name, over, false
}

// drawBeside puts the chords into the tracks that the tuner hears.
func (c *control) drawBeside(p *picture, now time.Time) {
	from := c.wired()
	if p.Tuner == nil || p.Tuner.State != tunerListening || c.tuner == nil || from == nil {
		c.places = nil
		return
	}
	inputs, _, _ := inputsNamed(from, c.seen.recorder.Spec.ChordInputs())
	heard, before := c.chordsNow(now), c.places
	c.places = map[string]*tunersPlace{}
	for _, input := range inputs {
		var tracks []*picturedTrack
		note, several := 0, false
		for index := range p.Tracks {
			track := &p.Tracks[index]
			if !slices.ContainsFunc(input.channels, isNamed(track.Name)) || !slices.ContainsFunc(c.tuner.wish.channels, func(each tunerInput) bool { return each.Name == track.Name }) {
				continue
			}
			tracks = append(tracks, track)
			if note == 0 && track.Pitch != nil {
				note, several = track.Pitch.Note, c.tuner.take().several[track.Name]
			}
		}
		place := before[input.name]
		if place == nil {
			place = &tunersPlace{}
		}
		c.places[input.name] = place
		says := heard.of(input.name)
		if now.Sub(says.soundedAt) > chordContact {
			says = songChords{}
		}
		name, over, isNote := place.look(now, says, note, several)
		for _, track := range tracks {
			switch {
			case track.Chord != nil: // An input before it in the list has the track too.
			case name != "":
				track.Pitch, track.Chord = nil, &picturedBeside{name, over}
			case !isNote:
				track.Pitch = nil
			}
		}
	}
}
