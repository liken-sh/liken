package chordear

import "math"

const (
	// chords are the 12 major ones and then the 12 minor ones. noChord is the state after them.
	chords  = 24
	noChord = chords
	states  = chords + 1
	keys    = 12

	// lookBack is how many frames the filter goes back when something new arrives. A name can
	// change until then: 1.5 s.
	lookBack = 15

	// trust is how much one frame counts. Neighbors hear mostly the same sound, so it's less
	// than 1.
	trust = 0.3

	// quietly is how much noise without a chord counts, against a chord.
	quietly = 0.02

	// keyStays is the chance that the music stays in its key for a frame.
	keyStays = 0.9998

	// toSilence is the share of changes that lead to no chord.
	toSilence = 0.03
)

// belief is how likely each chord is in each of 12 keys. A minor song has the key of its
// relative major, because both have the same chords.
type belief [keys][states]float64

// step is one frame: what the filter believed then, how well each chord fits the sound, and how
// likely a change was.
type step struct {
	belief belief
	fits   [states]float64
	change float64
}

// filter follows the chords. A name depends on the sound, on the chord before, and on the key.
type filter struct {
	inKey  [keys][states]int // the chord as a step of the key: 0 is I, 7 is V, and 21 is vi
	past   []step
	count  int
	next   belief
	likely [states]float64
	ahead  belief
	start  belief // before any sound
}

// newFilter returns a filter that goes this many frames back.
func newFilter(back int) *filter {
	f := &filter{past: make([]step, back+1)}
	for key := range keys {
		for chord := range chords {
			f.inKey[key][chord] = (chord%12-key+12)%12 + chord/12*12
		}
		f.inKey[key][noChord] = noChord
	}
	for key := range keys {
		for chord := range chords {
			f.start[key][chord] = usual[f.inKey[key][chord]] * 0.9 / keys
		}
		f.start[key][noChord] = 0.1 / keys
	}
	return f
}

func (f *filter) reset() { f.count = 0 }

// rewind forgets the frames from this one on, so that they can be heard again. It has to be one
// that back still reaches.
func (f *filter) rewind(frame int) { f.count = frame }

// follow writes what comes after from when the chord changes.
func (f *filter) follow(key int, from, to *[states]float64) {
	inKey := &f.inKey[key]
	*to = [states]float64{}
	for chord := range chords {
		row, weight := &follows[inKey[chord]], from[chord]*(1-toSilence)
		for then := range chords {
			to[then] += weight * row[inKey[then]]
		}
		to[noChord] += from[chord] * toSilence
	}
	for then := range chords {
		to[then] += from[noChord] * usual[inKey[then]]
	}
}

// lead is the same backwards: how well a chord leads to what came after it.
func (f *filter) lead(key int, after, out *[states]float64) {
	inKey := &f.inKey[key]
	out[noChord] = 0
	for chord := range chords {
		row := &follows[inKey[chord]]
		var sum float64
		for then := range chords {
			sum += row[inKey[then]] * after[then]
		}
		out[chord] = sum*(1-toSilence) + after[noChord]*toSilence
		out[noChord] += usual[inKey[chord]] * after[chord]
	}
}

// hear takes how well each chord fits a frame, as logarithms that count in full, and the chance
// that the chord changed since the last one.
func (f *filter) hear(fits *[chords]float64, quiet bool, change float64) {
	now := &f.past[f.count%len(f.past)]
	now.change = change
	var sum float64
	for chord, fit := range fits {
		now.fits[chord] = math.Exp(fit)
		sum += now.fits[chord]
	}
	for chord := range chords {
		now.fits[chord] /= sum
	}
	now.fits[noChord] = quietly
	if quiet {
		now.fits[noChord] = 8
	}
	if f.count == 0 {
		// The first frame can have changed too, so that all starts are alike.
		f.advance(&f.start, now)
	} else {
		f.advance(&f.past[(f.count-1)%len(f.past)].belief, now)
	}
	f.count++
}

// expect writes how likely each chord is that began after a frame, when a change was as likely as
// this. The filter itself stays as it is.
func (f *filter) expect(frame int, change float64, fits *[chords]float64, out *[states]float64) {
	*out = [states]float64{}
	var changed [states]float64
	var sum float64
	for key := range keys {
		before := &f.start[key]
		if frame >= 0 {
			before = &f.past[frame%len(f.past)].belief[key]
		}
		f.follow(key, before, &changed)
		for chord := range chords {
			value := ((1-change)*before[chord] + change*changed[chord]) * math.Exp(fits[chord])
			out[chord] += value
			sum += value
		}
	}
	for chord := range chords {
		out[chord] /= sum
	}
}

func (f *filter) advance(before *belief, now *step) {
	var changed [states]float64
	var mean [states]float64
	after := &f.ahead
	for key := range keys {
		f.follow(key, &before[key], &changed)
		for chord := range states {
			after[key][chord] = (1-now.change)*before[key][chord] + now.change*changed[chord]
			mean[chord] += after[key][chord] / keys
		}
	}
	var sum float64
	for key := range keys {
		for chord := range states {
			value := (keyStays*after[key][chord] + (1-keyStays)*mean[chord]) * now.fits[chord]
			now.belief[key][chord] = value
			sum += value
		}
	}
	for key := range keys {
		for chord := range states {
			now.belief[key][chord] /= sum
		}
	}
}

// back gives how likely each chord is in the last frames, from the newest one back, with all
// that was heard since. It stops at the first frame, or when it has gone as far as it can.
func (f *filter) back(tell func(ago int, likely *[states]float64)) {
	after := &f.next
	for key := range keys {
		for chord := range states {
			after[key][chord] = 1
		}
	}
	for ago := 0; ago < len(f.past) && ago < f.count; ago++ {
		at := &f.past[(f.count-1-ago)%len(f.past)]
		likely := &f.likely
		*likely = [states]float64{}
		var sum float64
		for key := range keys {
			for chord := range states {
				value := at.belief[key][chord] * after[key][chord]
				likely[chord] += value
				sum += value
			}
		}
		for chord := range likely {
			likely[chord] /= sum
		}
		tell(ago, likely)
		var most float64
		for key := range keys {
			var led [states]float64
			for chord := range states {
				after[key][chord] *= at.fits[chord]
			}
			f.lead(key, &after[key], &led)
			for chord := range states {
				after[key][chord] = (1-at.change)*after[key][chord] + at.change*led[chord]
				most = max(most, after[key][chord])
			}
		}
		for key := range keys {
			for chord := range states {
				after[key][chord] /= most
			}
		}
	}
}

// usually is what follows a chord in the keys that the filter believes in.
func (f *filter) usually(chord int, out *[chords]float64) {
	*out = [chords]float64{}
	if f.count == 0 || chord == noChord {
		return
	}
	belief := &f.past[(f.count-1)%len(f.past)].belief
	for key := range keys {
		var sum float64
		for _, value := range belief[key] {
			sum += value
		}
		for then := range chords {
			out[then] += sum * follows[f.inKey[key][chord]][f.inKey[key][then]]
		}
	}
}
