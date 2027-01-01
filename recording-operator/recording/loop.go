package recording

// Loop is a chord loop that goes around while the clock runs, so that every
// Sequencer knows the chord of now and the next one.
//
// Like the tempo, somebody's keys or kubectl write it, and no field is required.
type Loop struct {
	// Bars has the chords of each bar: one, two with a space between them, or none
	// when the chord before goes on.
	Bars []string `json:"bars,omitempty"`
	// Begins says which bar is the first one. Without it, and for any other start of
	// the clock, that's bar 1.
	Begins *LoopBegin `json:"begins,omitempty"`
	// Learn is there while somebody teaches the loop. Bars stays as it was until then.
	Learn *Learn `json:"learn,omitempty"`
	// Listen is there while the clock waits for somebody to play the loop.
	Listen *Listen `json:"listen,omitempty"`
	// Off keeps the loop, and the Sequencers play as if there were none.
	Off bool `json:"off,omitempty"`
}

// LoopBegin is a bar of one start of the clock.
type LoopBegin struct {
	// StartAt is the Clock.StartAt of that start, letter for letter.
	StartAt string `json:"startAt"`
	Bar     int    `json:"bar"`
}

// Learn is a loop that somebody teaches.
type Learn struct {
	LoopBegin
	// Length is how many bars the loop will have.
	Length int `json:"length"`
	// Heard has the first bars, as Loop.Bars has them.
	Heard []string `json:"heard,omitempty"`
}

// Listen is a start of the clock whose count-in goes on until somebody plays.
type Listen struct {
	// StartAt is the Clock.StartAt of that start, letter for letter.
	StartAt string `json:"startAt"`
	// EnterAt is the beat of the count-in with which bar 1 begins, from 1. Without it,
	// the count-in goes on.
	EnterAt int `json:"enterAt,omitempty"`
}
