package main

// The sounds that somebody plays in a test. The tuner and the chord finder of a test
// (fakepitches_test.go and fakechords_test.go) hear no samples. A sound says what they are to find.

import "math"

// tone is one string, some strings, or another sound.
type tone struct {
	// hertz is what the tuner says about it, and zero for a sound without a pitch. level is in
	// dBFS.
	hertz, level float64
	// several means that hertz is the common pitch of some strings, and chord is the name of
	// what they play.
	several bool
	chord   string
	// bend is how many cents the pitch is off at a time, or nil.
	bend func(seconds float64) float64
}

func sine(hertz, level float64) *tone { return &tone{hertz: hertz, level: level} }

// vibrato is a long note whose pitch goes up and down by some cents.
func vibrato(hertz, level, cents float64) *tone {
	note := sine(hertz, level)
	note.bend = func(seconds float64) float64 { return cents * math.Sin(2*math.Pi*5.5*seconds) }
	return note
}

// noise has no pitch and is no chord.
func noise(level float64) *tone { return &tone{level: level} }
