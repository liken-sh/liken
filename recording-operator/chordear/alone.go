package chordear

const (
	// Somebody plays one note at a time when the second one was, on average over so many frames, less
	// than this against the strongest. A chord that somebody picks has more, because its strings
	// ring on.
	melodyLasts = 10
	melodyOther = 0.2

	// melodyEnds is how much it takes to end a melody, so that the screen doesn't go back and forth
	// between a note and a chord.
	melodyEnds = 0.25

	// chordOther is how strong a second note is in a chord that was just struck.
	chordOther = 0.25
)

// alone tells one note at a time from a chord, by the 12 notes that explain the sound.
type alone struct {
	other  [melodyLasts]float64 // how strong the second note was in each frame
	count  int
	chord  bool // the newest strike was one of a chord
	melody bool
}

func (a *alone) reset() { a.count, a.chord, a.melody = 0, false, false }

func (a *alone) hear(notes *[12]float64) {
	a.other[a.count%melodyLasts] = second(notes)
	a.count++
	frames := min(melodyLasts, a.count)
	var others float64
	for _, other := range a.other[:frames] {
		others += other / float64(frames)
	}
	limit := melodyOther
	if a.melody {
		limit = melodyEnds
	}
	a.melody = !a.chord && others < limit
}

// struck takes the sound since a strike. A chord ends the melody before it at once, and it stays a
// chord when only its lowest string still rings.
func (a *alone) struck(notes *[12]float64) {
	if a.chord = second(notes) >= chordOther; a.chord {
		a.melody = false
	}
}

func (a *alone) now() bool { return a.melody }

// second is how strong the second one of the notes is, against the strongest.
func second(notes *[12]float64) float64 {
	first, second := 1e-9, 0.0
	for _, much := range notes {
		if much > first {
			first, second = much, first
		} else {
			second = max(second, much)
		}
	}
	return second / first
}
