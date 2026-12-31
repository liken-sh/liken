package chordear

import (
	"math"
	"math/rand/v2"
)

// A band makes music from nothing, so that the Ear can learn and be tested without anybody's
// recording. Its strings, organ, piano, bass, drums, and voice are simple models of the real
// ones, and what they play follows the same keys as the filter.
type band struct {
	*rand.Rand
	cents float64 // how far the tuning is off, in semitones
}

// played is a chord with the seconds in which it sounds.
type played struct {
	chord    int
	from, to float64
}

func newBand(seed uint64) *band {
	random := rand.New(rand.NewPCG(seed, 1))
	return &band{Rand: random, cents: random.NormFloat64() * 0.22}
}

func (b *band) uniform(from, to float64) float64 { return from + b.Float64()*(to-from) }

func pick[T any](b *band, from ...T) T { return from[b.IntN(len(from))] }

// weighted picks a place of a list, each as often as its number says.
func (b *band) weighted(often []float64) int {
	var sum float64
	for _, each := range often {
		sum += each
	}
	at := b.Float64() * sum
	for i, each := range often {
		if at -= each; at < 0 {
			return i
		}
	}
	return len(often) - 1
}

// add puts a sound into another one from a sample on.
func add(to, sound []float64, at int, loud float64) {
	for i, value := range sound {
		if at+i >= len(to) {
			return
		}
		to[at+i] += value * loud
	}
}

// pluck is a string: what goes around in it loses its high notes first.
func (b *band) pluck(note float64, samples int, ring, bright float64) []float64 {
	period := earRate / hertz(note+b.cents)
	length := int(period - 0.5)
	rest := period - 0.5 - float64(length)
	bend := (1 - rest) / (1 + rest)
	at := max(1, int(float64(length)*b.uniform(0.1, 0.3)))
	out := make([]float64, samples)
	shape := func(i int) float64 {
		if i < at {
			return float64(i) / float64(at)
		}
		return 1 - float64(i-at)/float64(max(1, length-1-at))
	}
	past := func(i int) float64 {
		if i < 0 {
			return 0
		}
		return out[i]
	}
	var before, passed float64
	for i := range out {
		var hit float64
		if i < length-1 {
			hit = (shape(i+1)-shape(i))*3 + b.NormFloat64()*0.05
		}
		soft := bright*hit + (1-bright)*before
		loop := ring / 2 * (bend*past(i-length) + (1+bend)*past(i-length-1) + past(i-length-2))
		out[i] = soft + bend*passed - bend*past(i-1) + loop
		before, passed = hit, soft
	}
	return out
}

// partials is a sound of sines, as an organ, a piano, and a voice have.
func (b *band) partials(note float64, samples int, loud func(int) float64, decay, vibrato float64) []float64 {
	out := make([]float64, samples)
	base := hertz(note + b.cents)
	for partial := 1; partial < 16 && base*float64(partial) < 5600; partial++ {
		much, phase := loud(partial), b.uniform(0, 2*math.Pi)
		if much == 0 {
			continue
		}
		fall := math.Exp(-decay * (1 + 0.3*float64(partial)) / earRate)
		step := 2 * math.Pi * base * float64(partial) / earRate
		for i := range out {
			out[i] += much * math.Sin(phase)
			much *= fall
			phase += step
			if vibrato > 0 {
				phase += step * vibrato * math.Cos(2*math.Pi*5.5*float64(i)/earRate)
			}
		}
	}
	for i := range min(samples, earRate/200) {
		out[i] *= float64(i) / (earRate / 200)
	}
	return out
}

func piano(partial int) float64 { return math.Pow(float64(partial), -1.3) }

func reed(partial int) float64 { return 1 / float64(partial) }

func organ(partial int) float64 {
	return [16]float64{0, 1, 0.7, 0.5, 0.4, 0.1, 0.3, 0.05, 0.3}[partial]
}

func voice(partial int) float64 {
	if partial > 2 && partial < 6 {
		return 2 / float64(partial)
	}
	return 1 / float64(partial)
}

// notesOf is a chord as steps from its root, sometimes with more than three notes.
func (b *band) notesOf(chord int, rich float64) []int {
	if b.Float64() < rich {
		if chord >= 12 {
			return pick(b, []int{0, 3, 7, 10}, []int{0, 3, 7, 10}, []int{0, 2, 3, 7, 10})
		}
		return pick(b, []int{0, 4, 7, 10}, []int{0, 4, 7, 11}, []int{0, 2, 4, 7}, []int{0, 4, 7, 9})
	}
	if chord >= 12 {
		return []int{0, 3, 7}
	}
	return []int{0, 4, 7}
}

// grip is where a hand on six strings finds the notes of a chord, the root lowest.
func (b *band) grip(root int, steps []int) (out []int) {
	capo := b.IntN(8)
	for _, open := range []int{40, 45, 50, 55, 59, 64} {
		var can []int
		for fret := range 4 {
			for _, step := range steps {
				if note := open + capo + fret; note%12 == (root+step)%12 && (len(out) > 0 || step == 0) {
					can = append(can, note)
				}
			}
		}
		if len(can) > 0 {
			out = append(out, pick(b, can...))
		}
	}
	if len(out) > 4 && b.Float64() < 0.4 {
		out = out[b.IntN(2):]
	}
	if b.Float64() < 0.25 {
		out = out[max(0, len(out)-3):]
	}
	return out
}

// keys is a chord as a hand plays it on a keyboard, in any inversion.
func (b *band) keys(root int, steps []int) (out []int) {
	low := 46 + b.IntN(12)
	for _, step := range steps {
		out = append(out, low+((root+step-low)%12+12)%12)
	}
	return out
}

// deep is a note of a bass, from E up.
func deep(class int) int {
	if class < 4 {
		return class + 36
	}
	return class + 24
}

func loudness(sound []float64) float64 {
	var sum float64
	for _, value := range sound {
		sum += value * value
	}
	return math.Sqrt(sum/float64(len(sound))) + 1e-9
}
