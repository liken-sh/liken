package chordear

import "math"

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

	// leastAbove is how much the notes above the bass add up to, on average over aboveLasts frames,
	// when somebody plays a chord. In drums alone, the kick has a pitch in the bass, and the
	// arithmetic would be sure of a chord on it. Drums add up to about 0.7. The lowest power chord
	// of a guitar has one note above the bass, and with the overtones it adds up to 1.
	leastAbove = 0.8
	aboveLasts = 10

	// A chord still rings for ringsOn frames after that. Its high notes die away first, so the sum
	// falls to that of drums while everybody hears the chord.
	ringsOn = 40
)

// fitter finds the notes that explain a spectrum together with their overtones. No note is
// below zero, so an overtone of one note isn't heard as another.
type fitter struct {
	sound   [notes][bins]float64  // what each note sounds like
	overlap [notes][notes]float64 // how much two notes sound alike
	upper   [notes]float64        // how much a note counts above, and in the bass
	lower   [notes]float64
}

func newFitter() *fitter {
	f := &fitter{}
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
// halves have the length 1. It returns what the notes above added up to before that.
func (f *fitter) fit(spectrum *[bins]float64, out *[numbers]float64) (above float64) {
	var wanted, has [notes]float64
	for note := range notes {
		for bin := range bins {
			wanted[note] += f.sound[note][bin] * spectrum[bin]
		}
	}
	for range sweeps {
		for note := range notes {
			rest := wanted[note]
			for other := range notes {
				rest -= has[other] * f.overlap[other][note]
			}
			has[note] = max(0, has[note]+rest/f.overlap[note][note])
		}
	}
	*out = [numbers]float64{}
	for note, much := range has {
		class := (lowestNote + note) % 12
		out[class] += much * f.upper[note]
		out[12+class] += much * f.lower[note]
	}
	for half := 0; half < numbers; half += 12 {
		length := 0.0
		for i := half; i < half+12; i++ {
			length += out[i] // The square of its root.
			out[i] = math.Sqrt(out[i])
		}
		if half == 0 {
			above = length
		}
		for i := half; i < half+12; i++ {
			out[i] /= math.Sqrt(length) + 1e-6
		}
	}
	return above
}
