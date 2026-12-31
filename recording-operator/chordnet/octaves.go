package chordnet

import "math"

const (
	octaves    = 7
	inOctave   = Bins / octaves
	lowestTone = 32.70319566257483 // C1

	// halves is how many samples on each side count when the rate is halved.
	halves = 31

	// waveKept is how much sound each octave keeps. It has space for the longest filter, and the
	// oldest part goes when the end is reached.
	waveKept = 2048

	// framesOpen is how many frames can have some octaves and still wait for the lowest one, whose
	// filters hear 0.8 s before and after the middle of a frame.
	framesOpen = 64
)

// tone is a filter for one bin. It is as long before its middle as after it, and the numbers on
// both sides are the same, or the opposite.
type tone struct {
	middle float32
	even   []float32 // from the sample beside the middle on
	odd    []float32
}

// octave hears 12 semitones, at a rate of its own.
type octave struct {
	wave  []float32
	first int // the number of the sample at the start of wave
	hop   int
	scale float32
	next  int // the next frame
	half  int // the next sample for the octave below
}

// spectrum turns sound into frames. The highest octave has 36 filters, and each octave below has
// the same ones, with the sound at half the rate. So a low note has a long filter, and all of them
// cost little.
type spectrum struct {
	tones   [inOctave]tone
	reach   int // of the longest filter, on each side
	halve   [halves + 1]float32
	octaves [octaves]octave
	open    [framesOpen][Bins]float32
}

func newSpectrum(hop int) *spectrum {
	s := &spectrum{}
	for i := range s.tones {
		frequency := lowestTone * math.Pow(2, float64(octaves-1)+float64(i)/inOctave)
		length := Rate / frequency / (math.Pow(2, 1.0/inOctave) - 1)
		reach := int(length / 2)
		s.reach = max(s.reach, reach)
		sum := 1.0
		shape := make([]float64, reach+1)
		for j := 1; j <= reach; j++ {
			shape[j] = 0.5 + 0.5*math.Cos(2*math.Pi*float64(j)/length)
			sum += 2 * shape[j]
		}
		t := tone{middle: float32(math.Sqrt(length) / sum), even: make([]float32, reach), odd: make([]float32, reach)}
		for j := 1; j <= reach; j++ {
			sin, cos := math.Sincos(2 * math.Pi * frequency / Rate * float64(j))
			t.even[j-1] = float32(shape[j] * cos * math.Sqrt(length) / sum)
			t.odd[j-1] = float32(shape[j] * sin * math.Sqrt(length) / sum)
		}
		s.tones[i] = t
	}
	sum := 0.0
	var low [halves + 1]float64
	for i := range low {
		x := 0.44 * float64(i)
		low[i] = 0.5 + 0.5*math.Cos(math.Pi*float64(i)/(halves+1))
		if i > 0 {
			low[i] *= math.Sin(math.Pi*x) / (math.Pi * x)
			sum += low[i]
		}
		sum += low[i]
	}
	for i := range low {
		s.halve[i] = float32(low[i] / sum)
	}
	for i := range s.octaves {
		s.octaves[i] = octave{wave: make([]float32, 0, waveKept), hop: hop >> i, scale: float32(math.Pow(2, float64(i)/2))}
	}
	s.reset()
	return s
}

// reset begins with silence before the first sample.
func (s *spectrum) reset() {
	for i := range s.octaves {
		o := &s.octaves[i]
		o.wave = o.wave[:s.reach]
		clear(o.wave)
		o.first, o.next, o.half = -s.reach, 0, 0
	}
}

// hear takes one sample, and gives each frame that it completes to take.
func (s *spectrum) hear(sample float32, take func(*[Bins]float32)) {
	for i := range s.octaves {
		o := &s.octaves[i]
		o.add(sample, s.reach)
		end := o.first + len(o.wave)
		if o.next*o.hop+s.reach < end {
			frame := &s.open[o.next%framesOpen]
			s.measure(o, frame[(octaves-1-i)*inOctave:][:inOctave])
			o.next++
			if i == octaves-1 {
				take(frame)
			}
		}
		if i == octaves-1 || 2*o.half+halves >= end {
			return
		}
		sample = s.halved(o)
		o.half++
	}
}

// add puts a sample at the end. When there's no space, the samples that no filter needs any more
// go. That's never close to the start, because an octave measures a frame as soon as it can.
func (o *octave) add(sample float32, reach int) {
	if len(o.wave) == cap(o.wave) {
		needed := min(o.next*o.hop-reach, 2*o.half-halves) - o.first
		o.first += needed
		o.wave = o.wave[:copy(o.wave, o.wave[needed:])]
	}
	o.wave = append(o.wave, sample)
}

func (s *spectrum) measure(o *octave, out []float32) {
	middle := o.next*o.hop - o.first
	// Both sides are folded once for all filters.
	var together, apart [waveKept / 2]float32
	after, before := o.wave[middle+1:][:s.reach], o.wave[middle-s.reach:middle]
	for i, value := range after {
		other := before[len(before)-1-i]
		together[i], apart[i] = value+other, value-other
	}
	for i := range out {
		t := &s.tones[i]
		even := t.middle*o.wave[middle] + dot(t.even, together[:len(t.even)])
		odd := dot(t.odd, apart[:len(t.odd)])
		out[i] = o.scale * float32(math.Sqrt(float64(even*even+odd*odd)))
	}
}

func (s *spectrum) halved(o *octave) float32 {
	middle := 2*o.half - o.first
	sum := s.halve[0] * o.wave[middle]
	for i, weight := range s.halve[1:] {
		sum += weight * (o.wave[middle+1+i] + o.wave[middle-1-i])
	}
	return sum
}
