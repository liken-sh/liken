package chordear

import (
	"testing"
	"time"
)

// Somebody strums the next chord. From its name on, the chord before it is over, and has an end.
func TestAChordThatAStrikeEndedHasAnEnd(t *testing.T) {
	t.Parallel()
	g := newGuitarist(5)
	g.strum([6]int{0, 45, 52, 57, 60, 64}, 0.5, 3.5, false)  // Am
	g.strum([6]int{41, 48, 53, 57, 60, 65}, 3.5, 6.5, false) // F
	ear := listens(t, earRate)
	var s State
	for sound := g.sound(); len(sound) >= earRate/20; sound = sound[earRate/20:] {
		ear.Hear(sound[:earRate/20])
		ear.At(ear.Heard(), &s)
		for _, past := range s.Past {
			if past.To <= past.From {
				t.Fatalf("at %v, %s is over and went from %v to %v; now is %s", ear.Heard(), past.Chord.Name(), past.From, past.To, s.Now.Chord.Name())
			}
		}
	}
}

// Four chords go around. Once the Ear knows them, a strike doesn't take away what comes next
// before the filter has its chord. It's away only for the moment in which it becomes the one of now.
func TestAStrikeKeepsTheNextChord(t *testing.T) {
	t.Parallel()
	g := newGuitarist(5)
	const lasts, rounds = 2.0, 8
	chords := []([6]int){{0, 45, 52, 57, 60, 64}, {41, 48, 53, 57, 60, 65}, {0, 48, 52, 55, 60, 64}, {43, 47, 50, 55, 59, 67}} // Am F C G
	for i := range 4 * rounds {
		at := 0.5 + lasts*float64(i)
		g.strum(chords[i%4], at, at+lasts, false)
	}
	ear := listens(t, earRate)
	var s State
	var without, looks, same int
	for sound := g.sound(); len(sound) >= earRate/20; sound = sound[earRate/20:] {
		ear.Hear(sound[:earRate/20])
		if ear.At(ear.Heard(), &s); ear.Heard() > 40*time.Second && ear.Heard() < 64*time.Second {
			looks++
			if !s.HasNext {
				without++
			} else if s.Next.Chord.Root == s.Now.Chord.Root {
				same++
			}
		}
	}
	if without > 12*3 || same > 0 {
		t.Errorf("%d of %d looks have no next chord, and in %d it's the one of now; want at most 3 for each of 12 changes, and none", without, looks, same)
	}
}
