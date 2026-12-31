package main

// The sounds that somebody plays in a test. A chord finder hears the samples, and the tuner of a
// test (fakepitches_test.go) says the pitch that the sound is known to have.

import (
	"math"
	"math/rand/v2"
)

// testRate is the sample rate of most tests. Interfaces have 48 kHz, but a
// test with that much sound takes long.
const testRate = 16000

// tone is one string, or another sound.
type tone struct {
	at func(seconds float64) float64
	// hertz is what the tuner says about it, and zero for a sound without a pitch. level is in
	// dBFS.
	hertz, level float64
	// several means that hertz is the common pitch of some strings.
	several bool
	// bend is how many cents the pitch is off at a time, or nil.
	bend func(seconds float64) float64
}

func sine(hertz, level float64) *tone {
	amplitude := math.Sqrt2 * math.Pow(10, level/20)
	return &tone{hertz: hertz, level: level, at: func(seconds float64) float64 { return amplitude * math.Sin(2*math.Pi*hertz*seconds+0.7) }}
}

// vibrato is a long note whose pitch goes up and down by some cents.
func vibrato(hertz, level, cents float64) *tone {
	note := sine(hertz, level)
	note.bend = func(seconds float64) float64 { return cents * math.Sin(2*math.Pi*5.5*seconds) }
	return note
}

func noise(level float64, chance *rand.Rand) *tone {
	amplitude := math.Pow(10, level/20)
	return &tone{level: level, at: func(float64) float64 { return amplitude * chance.NormFloat64() }}
}

func render(samples int, from float64, tones ...*tone) []int16 {
	return renderAt(testRate, samples, from, tones...)
}

func renderAt(rate, samples int, from float64, tones ...*tone) []int16 {
	out := make([]int16, samples)
	for index := range out {
		sum := 0.0
		for _, each := range tones {
			sum += each.at(from + float64(index)/float64(rate))
		}
		out[index] = int16(max(-32768, min(32767, math.Round(32768*sum))))
	}
	return out
}
