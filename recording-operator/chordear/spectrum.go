package chordear

import (
	"math"
	"math/cmplx"
)

const (
	// hop is how many samples lie between two frames, a tenth of a second.
	hop = earRate / 10

	// A low note needs a long window, so that its neighbor is another place in the spectrum. The
	// others get a short one, because the chord before must not be in it.
	longWindow  = 4096
	shortWindow = 2048

	// The spectrum has thirds of a semitone from lowestBin on, as MIDI notes. The bins below
	// splitNote come from the long window.
	lowestNote  = 28
	notes       = 72
	lowestBin   = lowestNote - 1
	perSemitone = 3
	bins        = (notes + 1 + 12) * perSemitone
	splitNote   = 45

	// The tuning comes from the bins between these notes.
	tunedFrom, tunedTo = 45, 88

	// tuningMemory is how much of the tuning stays from one frame to the next, about 20 s.
	// tuningDoubt holds it at 440 Hz at first, as so many clear frames would.
	tuningMemory = 1 - 1/200.0
	tuningDoubt  = 4.5
)

func hertz(note float64) float64 { return 440 * math.Pow(2, (note-69)/12) }

func binNote(bin int) float64 { return lowestBin + float64(bin)/perSemitone }

// window is a stretch of sound with what brings it to the bins.
type window struct {
	fft    *fft
	shape  []float64
	from   [bins]int
	weight [bins][]float64
	power  []float64
}

func newWindow(size int) *window {
	w := &window{fft: newFFT(size), shape: make([]float64, size), power: make([]float64, size/2+1)}
	var sum float64
	for i := range w.shape {
		w.shape[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(size-1))
		sum += w.shape[i]
	}
	for i := range w.shape {
		w.shape[i] /= sum
	}
	width := earRate / float64(size)
	for bin := range w.weight {
		note := binNote(bin)
		// A bin is at least as wide as the lines of the spectrum are apart.
		reach := max(1.0/perSemitone, 12*math.Log2(1+width/hertz(note)))
		var total float64
		for line := range size/2 + 1 {
			distance := math.Abs(69+12*math.Log2(max(float64(line)*width, 1)/440)-note) / reach
			if distance >= 1 {
				continue
			}
			if len(w.weight[bin]) == 0 {
				w.from[bin] = line
			}
			value := 0.5 + 0.5*math.Cos(math.Pi*distance)
			w.weight[bin] = append(w.weight[bin], value)
			total += value
		}
		for i := range w.weight[bin] {
			w.weight[bin][i] /= max(total, 1e-9)
		}
	}
	return w
}

// measure writes the magnitudes of the bins from..to. sound ends at end in a ring.
func (w *window) measure(ring []float32, end int, out *[bins]float64, from, to int) {
	size := len(w.shape)
	for i := range size {
		w.fft.data[i] = complex(float64(ring[(end-size+i+len(ring))%len(ring)])*w.shape[i], 0)
	}
	clear(w.fft.data[size:])
	w.fft.run()
	for i := range w.power {
		w.power[i] = cmplx.Abs(w.fft.data[i])
	}
	for bin := from; bin < to; bin++ {
		var sum float64
		for i, weight := range w.weight[bin] {
			sum += weight * w.power[w.from[bin]+i]
		}
		out[bin] = sum
	}
}

// tuning is how far the music is from 440 Hz, in semitones. Old recordings are often a third of
// a semitone off.
type tuning struct {
	turns   [bins]complex128
	sum     complex128
	loudest float64
}

func newTuning() *tuning {
	t := &tuning{}
	for bin := range t.turns {
		t.turns[bin] = cmplx.Exp(complex(0, 2*math.Pi*binNote(bin)))
	}
	return t
}

func (t *tuning) reset() { t.sum, t.loudest = 0, 0 }

// hear takes the peaks of a frame and returns the tuning of the last seconds.
func (t *tuning) hear(spectrum *[bins]float64) float64 {
	const from, to = (tunedFrom - lowestBin) * perSemitone, (tunedTo - lowestBin) * perSemitone
	peak := func(i int) bool {
		return i > from && i < to-1 && spectrum[i] > spectrum[i-1] && spectrum[i] >= spectrum[i+1]
	}
	var sum complex128
	energy := 1e-9
	for i := from; i < to; i++ {
		if peak(i) || peak(i-1) || peak(i+1) {
			sum += complex(spectrum[i], 0) * t.turns[i]
			energy += spectrum[i]
		}
	}
	t.loudest = max(t.loudest, energy)
	t.sum *= tuningMemory
	if energy > t.loudest*1e-3+1e-7 {
		t.sum += sum / complex(energy, 0)
	}
	return t.now()
}

func (t *tuning) now() float64 { return cmplx.Phase(t.sum+tuningDoubt) / (2 * math.Pi) }

// retune moves a spectrum to 440 Hz.
func retune(spectrum, out *[bins]float64, semitones float64) {
	whole := math.Floor(semitones * perSemitone)
	rest := semitones*perSemitone - whole
	for i := range out {
		a := min(max(i+int(whole), 0), bins-1)
		b := min(a+1, bins-1)
		out[i] = spectrum[a]*(1-rest) + spectrum[b]*rest
	}
}

// whiten keeps what stands out from its neighborhood of an octave. So the color of an
// instrument and the loudness count less.
func whiten(spectrum, out *[bins]float64) {
	var mean, spread, variance [bins]float64
	neighborhood(spectrum, &mean)
	for i := range spread {
		spread[i] = (spectrum[i] - mean[i]) * (spectrum[i] - mean[i])
	}
	neighborhood(&spread, &variance)
	for i := range out {
		out[i] = 0
		if above := spectrum[i] - mean[i]; above > 0 {
			out[i] = above / math.Pow(math.Sqrt(max(variance[i], 1e-14))+1e-6, 0.7)
		}
	}
}

// neighborhood is the average of the bins up to half an octave away on both sides.
func neighborhood(of, out *[bins]float64) {
	const reach = 6 * perSemitone
	at := func(i int) float64 { return of[min(max(i, 0), bins-1)] }
	var sum float64
	for i := -reach; i <= reach; i++ {
		sum += at(i)
	}
	for i := range out {
		out[i] = sum / (2*reach + 1)
		sum += at(i+reach+1) - at(i-reach)
	}
}

// fft is a Fourier transform in place, for sizes that are powers of 2.
type fft struct {
	data  []complex128
	turns []complex128
	swap  []int
}

func newFFT(size int) *fft {
	f := &fft{data: make([]complex128, size), turns: make([]complex128, size/2), swap: make([]int, size)}
	for i := range f.turns {
		f.turns[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/float64(size)))
	}
	for i := range f.swap {
		for bit, other := 1, size/2; bit < size; bit, other = bit*2, other/2 {
			if i&bit != 0 {
				f.swap[i] |= other
			}
		}
	}
	return f
}

func (f *fft) run() {
	for i, j := range f.swap {
		if i < j {
			f.data[i], f.data[j] = f.data[j], f.data[i]
		}
	}
	size := len(f.data)
	for half := 1; half < size; half *= 2 {
		step := size / (2 * half)
		for begin := 0; begin < size; begin += 2 * half {
			for i := range half {
				a, b := f.data[begin+i], f.data[begin+i+half]*f.turns[i*step]
				f.data[begin+i], f.data[begin+i+half] = a+b, a-b
			}
		}
	}
}
