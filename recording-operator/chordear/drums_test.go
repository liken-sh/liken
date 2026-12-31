package chordear

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// drumsAlone is a kick on the first beat, a snare on the second, and cymbals, at 120 beats a minute.
// The kick has a pitch, in Hz, and falls faster with a larger fall.
func drumsAlone(seconds int, pitch, fall float64) []float32 {
	random := rand.New(rand.NewPCG(1, 1))
	out := make([]float32, seconds*earRate)
	for i := range out {
		at := float64(i) / earRate
		kick, snare, cymbal := math.Mod(at, 1), math.Mod(at+0.5, 1), math.Mod(at, 0.25)
		out[i] = float32(0.5*math.Exp(-kick*fall)*math.Sin(2*math.Pi*pitch*kick+8*math.Exp(-kick*50)) +
			0.3*math.Exp(-snare*15)*(0.4*math.Sin(2*math.Pi*190*snare)+0.6*random.NormFloat64()) +
			0.1*math.Exp(-cymbal*60)*random.NormFloat64())
	}
	return out
}

// Somebody who plays along to a song that begins with drums reads no name, though a kick and a
// snare have a pitch.
func TestDrumsAloneAreNoChord(t *testing.T) {
	t.Parallel()
	own, err := chordnet.Own()
	if err != nil {
		t.Fatal(err)
	}
	for kick, sound := range map[string]struct{ pitch, fall float64 }{
		"long and low": {45, 8}, "long": {55, 8}, "long and high": {65, 8},
		"short and low": {45, 20}, "short": {55, 20}, "short and high": {65, 20},
	} {
		for name, test := range map[string]struct {
			net  Net
			late time.Duration
		}{
			"live":                      {nil, 0},
			"later":                     {nil, splitterLate},
			"with a net that's certain": {&knowingNet{chords: []int{inF}, arithmetic: 0.2, weight: 0.3}, splitterLate},
			"with the program's net":    {chordnet.New(own), splitterLate},
		} {
			t.Run(kick+", "+name, func(t *testing.T) {
				t.Parallel()
				ear := listens(t, earRate)
				if test.net != nil {
					ear = listensWith(t, earRate, test.net)
				}
				var sure, all int
				for left := drumsAlone(40, sound.pitch, sound.fall); len(left) > 0; left = left[earRate/10:] {
					ear.Hear(left[:earRate/10])
					if ear.Heard() < 10*time.Second {
						continue
					}
					all++
					if s := ear.state(test.late); s.Sounds && s.Now.Sure {
						sure++
					}
				}
				if 20*sure > all {
					t.Errorf("it's sure of a chord in %d of %d tenths of a second, want less than 5%%", sure, all)
				}
			})
		}
	}
}

// The lowest power chord of a guitar has only one note above the bass. When it rings for some
// seconds, the high notes and the overtones are gone long before the low ones.
func TestALowPowerChordIsNoDrum(t *testing.T) {
	t.Parallel()
	for _, every := range []int{1, 2, 4} {
		t.Run(fmt.Sprintf("every %d s", every), func(t *testing.T) {
			t.Parallel()
			b := newBand(3)
			out := make([]float64, 20*earRate)
			for at := 0; at < 20; at += every {
				for _, note := range []float64{40, 47, 52} {
					add(out, b.pluck(note, every*earRate, 0.997, 0.6), at*earRate, 1)
				}
			}
			none := make([]float64, len(out))
			ear := listens(t, earRate)
			for left := b.mix(out, none, none, none); len(left) > 0; left = left[earRate/10:] {
				ear.Hear(left[:earRate/10])
				if s := ear.state(0); ear.Heard() > 2*time.Second && (!s.Sounds || s.Now.Chord.Root != inE) {
					t.Errorf("after %v it hears %+v, want an E", ear.Heard(), s.Now)
				}
			}
			if s := ear.state(splitterLate); !s.Sounds || !s.Now.Sure || s.Now.Chord.Root != inE {
				t.Errorf("later it hears %+v, want an E that's sure", s.Now)
			}
		})
	}
}
