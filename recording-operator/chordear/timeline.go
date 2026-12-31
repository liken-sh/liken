package chordear

import (
	"time"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

const (
	// quietest is the loudness under which nothing sounds, about -74 dB of full scale. It's the only
	// thing here that depends on the level, so it's far below a soft passage on a phone at half of
	// its volume. The noise of an input that nobody uses is about 20 dB lower.
	quietest = 2e-4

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

	// A net can have a limit for the last minute too. In a style that it doesn't know, such as
	// jazz, it's often sure for a while.
	longerLasts = 600

	// A net can have a limit for how often the chords changed in the last 40 s.
	busyLasts = 400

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
	ring   [remembered]stretch
	count  int
	limits chordnet.Sure
}

func (h *history) at(i int) *stretch { return &h.ring[i%remembered] }

func (h *history) first() int { return max(0, h.count-remembered) }

// clear says whether the roots of the last seconds and of the last minute, up to a chord, were as
// likely as the limits.
func (h *history) clear(i int, lately, longer float64) bool {
	return h.likely(i, latelyLasts, lately) && h.likely(i, longerLasts, longer)
}

func (h *history) likely(i, lasts int, limit float64) bool {
	var sum float64
	var frames int
	for from := i; from >= h.first() && h.at(i).end-h.at(from).end < lasts; from-- {
		if s := h.at(from); s.chord != noChord {
			sum += s.root
			frames += s.frames()
		}
	}
	return sum >= limit*float64(frames)
}

// changes is how many chords a minute began in the last busyLasts frames, up to the start of one.
func (h *history) changes(i int) float64 {
	end, count := h.at(i).first, 0
	for from := i; from >= h.first() && end-h.at(from).first < busyLasts; from-- {
		count++
	}
	return float64(count) * float64(time.Minute/frameTime) / busyLasts
}

// sureNext says whether a person can rely on a chord that comes after the one that they hear.
func (h *history) sureNext(now, i int) bool {
	limits, next := h.limits.Next, h.at(i)
	return next.sureRoot(limits.Root) && h.at(now).sureRoot(limits.Present) && h.clear(i, limits.Lately, limits.Longer) &&
		float64(next.frames()) >= limits.Heard*float64(time.Second/frameTime) &&
		(limits.Changes == 0 || h.changes(i) <= limits.Changes)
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
	count  int // frames
	last   []stretch
	limits chordnet.Sure
	done   history
	now    history // done, and then the last frames
	past   guesser
	after  [chords]float64 // what usually follows
}

// newTimeline returns one whose last frames can still change, this many beside the newest.
func newTimeline(back int) *timeline {
	t := &timeline{last: make([]stretch, back+1), limits: limitsOf(chordnet.Sure{})}
	t.reset()
	return t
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
	t.now.limits = t.limits
	for i := max(0, t.count-len(t.last)); i < t.count; i++ {
		t.now.add(&t.last[i%len(t.last)])
	}
}

// guess says what comes after the last chord.
func (t *timeline) guess(f *filter) {
	if t.now.count > 0 {
		f.usually(t.now.at(t.now.count-1).chord, &t.after)
		t.past.guess(&t.now, &t.done, t.count-1, &t.after)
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
