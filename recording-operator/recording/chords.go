package recording

// TakeChords are the chords of one take. A take in which nobody played a chord has an entry
// without any, so nobody looks for them again.
type TakeChords struct {
	Take string `json:"take"`
	// Inputs are the tracks that the chord finder heard, as one sound.
	Inputs []string    `json:"inputs"`
	Chords []TakeChord `json:"chords,omitempty"`
}

// TakeChord is a chord with its place in the files of the Recording, as Take.From counts it.
type TakeChord struct {
	// Name is empty where something sounds whose name isn't sure.
	Name   string `json:"name,omitempty"`
	From   int64  `json:"from"`
	Frames int64  `json:"frames"`
}
