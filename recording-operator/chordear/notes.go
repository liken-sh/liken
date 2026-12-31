package chordear

import (
	"math"
	"sync"
)

const (
	// overtones is how many partials a note has, and each is this much weaker than the one below
	// it. partialWidth is in semitones.
	overtones    = 12
	overtoneFall = 0.7
	partialWidth = 0.35

	// sweeps is how often the fit goes over all notes. After about ten, nothing changes.
	sweeps = 25

	// numbers is how many numbers describe a frame: twelve notes above, and twelve in the bass.
	numbers = 24

	// smoothed is over how many frames these numbers are an average.
	smoothed = 3
)

// fitter finds the notes that explain a spectrum together with their overtones. No note is
// below zero, so an overtone of one note isn't heard as another.
type fitter struct {
	*sounds
	classes [12]float64 // how much of each note the last sound had
}

type sounds struct {
	sound   [notes][bins]float64  // what each note sounds like
	overlap [notes][notes]float64 // how much two notes sound alike
	upper   [notes]float64        // how much a note counts above, and in the bass
	lower   [notes]float64
}

// soundsOfNotes are the same for each fitter, and take a while to make.
var soundsOfNotes = sync.OnceValue(newSounds)

func newFitter() *fitter { return &fitter{sounds: soundsOfNotes()} }

func newSounds() *sounds {
	f := &sounds{}
	for note := range notes {
		var length float64
		for bin := range bins {
			for partial := 1; partial <= overtones; partial++ {
				distance := (binNote(bin) - float64(lowestNote+note) - 12*math.Log2(float64(partial))) / partialWidth
				f.sound[note][bin] += math.Pow(overtoneFall, float64(partial-1)) * math.Exp(-distance*distance/2)
			}
			length += f.sound[note][bin] * f.sound[note][bin]
		}
		for bin := range bins {
			f.sound[note][bin] /= math.Sqrt(length)
		}
		f.upper[note] = between(float64(lowestNote+note), 44, 54, 76, 92)
		f.lower[note] = between(float64(lowestNote+note), 27, 29, 46, 56)
	}
	for a := range notes {
		for b := range notes {
			for bin := range bins {
				f.overlap[a][b] += f.sound[a][bin] * f.sound[b][bin]
			}
		}
	}
	return f
}

// between is 1 from b to c, and falls to 0 at a and d.
func between(x, a, b, c, d float64) float64 {
	return max(0, min(1, (x-a)/(b-a), (d-x)/(d-c)))
}

// fit writes 24 numbers: how much of each note, from C on, there is above and in the bass. Both
// halves have the length 1.
func (f *fitter) fit(spectrum *[bins]float64, out *[numbers]float64) {
	var wanted, has [notes]float64
	for note := range notes {
		for bin := range bins {
			wanted[note] += f.sound[note][bin] * spectrum[bin]
		}
	}
	// wanted becomes what the notes don't explain yet. Most notes have nothing and get nothing, so
	// only those that change cost a pass over the others.
	for range sweeps {
		for note := range notes {
			alike := &f.overlap[note]
			before := has[note]
			has[note] = max(0, before+wanted[note]/alike[note])
			if more := has[note] - before; more != 0 {
				for other := range notes {
					wanted[other] -= more * alike[other]
				}
			}
		}
	}
	*out, f.classes = [numbers]float64{}, [12]float64{}
	for note, much := range has {
		class := (lowestNote + note) % 12
		f.classes[class] += much
		out[class] += much * f.upper[note]
		out[12+class] += much * f.lower[note]
	}
	for half := 0; half < numbers; half += 12 {
		length := 0.0
		for i := half; i < half+12; i++ {
			length += out[i] // The square of its root.
			out[i] = math.Sqrt(out[i])
		}
		for i := half; i < half+12; i++ {
			out[i] /= math.Sqrt(length) + 1e-6
		}
	}
}
