package main

// The pitch of one channel over time. A single window of sound can mislead
// the detector, so a new note has to be there twice. Within a note, a small
// change is smoothed and a larger one isn't, because the player wants to see
// the vibrato.

import "math"

const (
	// oneNote is how many cents a pitch is away at most from the start of a
	// note that somebody holds, and from a doubted pitch that it confirms.
	oneNote = 100.0

	// oneStep is how many cents a pitch can move from one block to the next
	// without a doubt. A vibrato of a half step up and down at 7 Hz moves by
	// 180. A mistake of the detector is an octave or a fifth.
	oneStep = 200.0

	// smoothBelow is the change in cents below which a pitch is smoothed, and
	// smoothest is how much of a very small one counts.
	smoothBelow = 4.0
	smoothest   = 0.4

	// pitchHold is how many blocks without a pitch are only a breath in the
	// tone.
	pitchHold = 2

	// heldBlocks is how long somebody holds a note who plays, half a second.
	// A voice glides away sooner.
	heldBlocks = blocksPerSecond / 2
)

type pitchTrack struct {
	// hertz is zero while there is no pitch.
	hertz float64
	// doubted is a pitch that is far from hertz and came once.
	doubted float64
	missed  int
	// began is the pitch at the start of the held note, and held counts the
	// blocks since then.
	began float64
	held  int
}

// hear takes the pitch of the next block, or zero when it has none.
func (t *pitchTrack) hear(hertz float64) {
	switch {
	case hertz > 0 && t.hertz > 0 && apart(hertz, t.hertz) <= oneStep:
		share := max(smoothest, min(1, apart(hertz, t.hertz)/smoothBelow))
		t.hertz *= math.Pow(hertz/t.hertz, share)
		t.doubted, t.missed = 0, 0
	case hertz > 0 && t.doubted > 0 && apart(hertz, t.doubted) <= oneNote:
		*t = pitchTrack{hertz: hertz}
	default:
		t.doubted = hertz
		if t.missed++; t.missed > pitchHold {
			t.hertz = 0
		}
	}
	if t.hertz == 0 || t.began == 0 || apart(t.hertz, t.began) > oneNote {
		t.began, t.held = t.hertz, 0
	}
	t.held++
}

// holds reports whether somebody holds one note.
func (t *pitchTrack) holds() bool { return t.hertz > 0 && t.held > heldBlocks }

// apart returns the distance of two pitches in cents.
func apart(one, other float64) float64 { return math.Abs(1200 * math.Log2(one/other)) }
