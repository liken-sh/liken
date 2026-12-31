package chordear

import "time"

const (
	// quietest is the loudness under which nothing sounds, about -60 dB of full scale.
	quietest = 1e-3

	// remembered is how many chords the Ear keeps, about 20 minutes of a song.
	remembered = 512

	// shortest is how many frames a chord lasts at least. One that's shorter is a slip of the
	// ear, and the chord before goes on.
	shortest = 4

	// sureOfRoot and sureOfThird are how likely both have to be, on average over the frames of a
	// chord, so that 9 of 10 such chords were right in the songs of our tests.
	sureOfRoot  = 0.9
	sureOfThird = 0.92

	// Where the Ear is lost for a while, one clear chord isn't sure either. So the roots of the
	// last 16 s have to be likely too, on average. That keeps it quiet in most jazz.
	sureLately  = 0.85
	latelyLasts = 160

	// Live, a new chord waits this many frames before anybody reads it: fewer when it's clear.
	clearHolds   = 3
	clearRoot    = 0.75
	unclearHolds = 5

	// Live, the last settles frames have to be this clear too.
	settles   = 7
	sureStill = 0.9
)

// stretch is a chord with the frames in which it was heard, from first to before end.
type stretch struct {
	chord      int
	first, end int
	root, name float64 // The sums of how likely its root and its name were.
}

func (s *stretch) frames() int { return s.end - s.first }

// history is the chords one after the other, the last ones of them.
type history struct {
	ring  [remembered]stretch
	count int
}

func (h *history) at(i int) *stretch { return &h.ring[i%remembered] }

func (h *history) first() int { return max(0, h.count-remembered) }

// clear says whether the Ear knew the roots of the last seconds, up to a chord.
func (h *history) clear(i int) bool {
	var sum float64
	var frames int
	for from := i; from >= h.first() && h.at(i).end-h.at(from).end < latelyLasts; from-- {
		if s := h.at(from); s.chord != noChord {
			sum += s.root
			frames += s.frames()
		}
	}
	return sum >= sureLately*float64(frames)
}

// add puts a frame at the end. The chord before it goes on, or it's over. When it was only a
// slip, its frames belong to the chord before that.
func (h *history) add(frame *stretch) {
	if h.count > h.first()+1 {
		slip, before := h.at(h.count-1), h.at(h.count-2)
		if slip.chord != frame.chord && slip.frames() < shortest {
			before.end = slip.end
			h.count--
		}
	}
	if h.count > h.first() {
		if last := h.at(h.count - 1); last.chord == frame.chord {
			last.end = frame.end
			last.root += frame.root
			last.name += frame.name
			return
		}
	}
	*h.at(h.count) = *frame
	h.count++
}

// timeline is what was heard. The filter can still change the last frames, so they are apart.
type timeline struct {
	count int // frames
	last  [lookBack + 1]stretch
	done  history
	now   history // done, and then the last frames
	past  guesser
}

func (t *timeline) reset() {
	t.count, t.done.count, t.now.count = 0, 0, 0
	t.past.reset()
}

// add makes room for a frame. The oldest one is final from here on.
func (t *timeline) add() {
	slot := &t.last[t.count%len(t.last)]
	if t.count >= len(t.last) {
		before := t.done.count
		t.done.add(slot)
		if t.done.count < before || t.done.count == before && slot.chord != noChord {
			t.past.rename(t.done.count - 1)
		}
		t.past.hear(place{slot.chord, slot.root, slot.name, t.done.count - 1})
	}
	*slot = stretch{first: t.count, end: t.count + 1}
	t.count++
}

// finish makes the chords of all frames.
func (t *timeline) finish() {
	t.now = t.done
	for i := max(0, t.count-len(t.last)); i < t.count; i++ {
		t.now.add(&t.last[i%len(t.last)])
	}
}

// revise takes what the filter thinks now of a frame that isn't long ago.
func (t *timeline) revise(ago int, likely *[states]float64) {
	s := &t.last[(t.count-1-ago)%len(t.last)]
	s.chord = 0
	for chord := range likely {
		if likely[chord] > likely[s.chord] {
			s.chord = chord
		}
	}
	s.name, s.root = likely[s.chord], likely[s.chord]
	if s.chord < chords {
		s.root = likely[s.chord%12] + likely[s.chord%12+12]
	}
}

// steady says whether the last frames still belong to the chord that they began, so that a chord
// isn't sure any more when another one may have come.
func (t *timeline) steady() bool {
	now := t.now.at(t.now.count - 1)
	if now.frames() < settles {
		return false
	}
	for ago := 1; ago <= settles; ago++ {
		if last := t.last[(t.count-ago)%len(t.last)]; last.chord%12 != now.chord%12 || last.root < sureStill {
			return false
		}
	}
	return true
}

// timeOf is when somebody played what is clear in a frame.
func timeOf(frame int) time.Duration { return max(0, time.Duration(frame+1-clearAfter)*frameTime) }
