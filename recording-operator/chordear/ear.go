// Package chordear hears chords in sound and says which one comes next.
//
// It's arithmetic and nothing else. It has no goroutines, no network, and no clock, and it
// makes no garbage after New. A time is a place in the sound: how much of it came before.
// The program around it knows when each sample was heard.
//
// An Ear isn't safe for two goroutines at once.
package chordear

import (
	"errors"
	"math"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

const (
	// MostHeard is how many chords of the past a State has.
	MostHeard = 32

	// MostInForm is how many chords a Form has.
	MostInForm = 64
)

// Ear hears one stream of sound.
type Ear struct {
	rate    int
	heard   int64 // samples, at the rate of the sound
	convert *resampler

	ring   [2 * longWindow]float32 // the last sound, at earRate
	at     int                     // where the next sample goes
	inHop  int
	loud   float64 // the sum of the squares of this hop
	long   *window
	short  *window
	tuning *tuning
	fitter *fitter
	last   [smoothed][numbers]float64
	mean   [numbers]float64 // of the last frames, what the names come from

	filter *filter
	names  *timeline
	fits   [chords]float64 // of this frame
	clock  beats
	take   func(float32)
	tell   func(int, *[states]float64)
	fresh  bool

	alone   alone
	samples int64 // at earRate
	strikes *strikes
	glance  *glance
	changes int // the frame in which a chord that was just struck is clear

	// second is nil without a net.
	second *secondHearing
}

// New returns an Ear for one channel of sound with this many samples a second. Rates from 8000
// to 192000 work.
func New(rate int) (*Ear, error) {
	if rate < 8000 || rate > 192000 {
		return nil, errors.New("the sample rate has to be between 8000 and 192000")
	}
	e := &Ear{
		rate: rate, convert: newResampler(rate, earRate), long: newWindow(longWindow), short: newWindow(shortWindow),
		tuning: newTuning(), fitter: newFitter(), filter: newFilter(lookBack), names: newTimeline(lookBack),
		strikes: newStrikes(),
	}
	e.glance = newGlance(e.long)
	// These are made once, because a closure for each call would be garbage.
	e.take, e.tell = e.sample, e.names.revise
	return e, nil
}

// NewWith returns an Ear that also asks a net, for places that are some seconds back. The net
// works only after Later.
func NewWith(rate int, net Net) (*Ear, error) {
	e, err := New(rate)
	if err != nil {
		return nil, err
	}
	e.second = newSecondHearing(rate, net)
	return e, nil
}

// Later says whether somebody will ask for places that are some seconds back. That's when a net
// is worth its work.
func (e *Ear) Later(on bool) {
	if e.second != nil {
		e.second.wanted = on
	}
}

// End says that no more sound comes before the next Restart. A person who hears the song later still
// asks for its last seconds.
func (e *Ear) End() {
	if e.second != nil {
		e.second.end()
	}
}

// Hear takes the next samples, of any number. Full scale is 1. Channels that belong together,
// as the two of a phone, have to be mixed to one before. It returns true when a State can
// differ from the one before.
func (e *Ear) Hear(samples []float32) bool {
	e.fresh = false
	for _, sample := range samples {
		e.convert.push(sample, e.take)
		if e.second != nil && e.second.on {
			e.second.convert.push(sample, e.second.take)
		}
	}
	e.heard += int64(len(samples))
	return e.fresh
}

// Heard is how much sound the Ear has heard, and the time of its next sample.
func (e *Ear) Heard() time.Duration {
	return time.Duration(float64(e.heard) / float64(e.rate) * float64(time.Second))
}

// Silent is for how much of the sound a person who heard it saw no chord.
func (e *Ear) Silent() time.Duration {
	names := &e.names.now
	if e.second != nil && e.second.on {
		names = &e.second.names.now
	}
	frames := 0
	for i := names.first(); i < names.count; i++ {
		if s := names.at(i); s.chord == noChord {
			frames += s.frames()
		}
	}
	return time.Duration(frames) * frameTime
}

// Beat tells the Ear about a beat of a clock that it can trust. Beats come in order, and at the
// latest a tenth of a second after they were played. One that is still to come is better, because
// the Ear can then place the next chord. While beats come, chords change only on beats.
func (e *Ear) Beat(b Beat) { e.clock.add(b) }

// ClockStopped says that no more beats come. Those that are still to come don't count.
func (e *Ear) ClockStopped() { e.clock.reset() }

// Restart forgets everything, for another song, or after a gap whose length nobody knows. The
// next sample is at 0 again.
func (e *Ear) Restart() {
	e.heard, e.at, e.inHop, e.loud = 0, 0, 0, 0
	clear(e.ring[:])
	e.last = [smoothed][numbers]float64{}
	e.convert.reset()
	e.tuning.reset()
	e.filter.reset()
	e.names.reset()
	e.clock.reset()
	e.samples, e.changes = 0, 0
	e.alone.reset()
	e.strikes.reset()
	e.glance.reset()
	if e.second != nil {
		e.second.reset()
	}
}

// sample takes one sample at earRate.
func (e *Ear) sample(value float32) {
	e.ring[e.at] = value
	e.at = (e.at + 1) % len(e.ring)
	e.loud += float64(value) * float64(value)
	if e.inHop++; e.inHop == hop {
		e.frame(math.Sqrt(e.loud / hop))
		e.inHop, e.loud, e.fresh = 0, 0, true
	}
	if e.samples++; e.samples%strikeHop == 0 && e.strikes.hear(e.ring[:], e.at) {
		e.struck()
	}
	if e.glance.due(e.samples) {
		e.look()
		e.fresh = true
	}
}

// struck is for a strike that was some looks ago.
func (e *Ear) struck() {
	struck := e.samples - strikeAfter*strikeHop
	e.changes = frameOf(time.Duration(struck)*time.Second/earRate) + clearAfter
	e.glance.strike(struck, int(struck/hop)-1)
}

// frame hears a tenth of a second.
func (e *Ear) frame(loudness float64) {
	var raw, tuned, clear [bins]float64
	const split = (splitNote - lowestBin) * perSemitone
	e.long.measure(e.ring[:], e.at, &raw, 0, split)
	e.short.measure(e.ring[:], e.at, &raw, split, bins)
	tuning := e.tuning.hear(&raw)
	retune(&raw, &tuned, tuning)
	whiten(&tuned, &clear)

	number := e.names.count
	e.fitter.fit(&clear, &e.last[number%smoothed])
	e.alone.hear(&e.fitter.classes)
	quiet := loudness < quietest
	mean := &e.mean
	*mean = [numbers]float64{}
	for ago := range smoothed {
		// Before the third frame, the first one stands for those that are missing.
		for i, value := range e.last[max(number-ago, 0)%smoothed] {
			mean[i] += value / smoothed
		}
	}
	fits := &e.fits
	scoreWith(&learned, mean, fits)
	for i := range fits {
		fits[i] *= trust
	}
	change := e.clock.change(number)
	live := change
	if e.clock.count == 0 && e.glance.believed() {
		live = betweenStrike
		if number == e.changes {
			live = onStrike
		}
	}
	e.filter.hear(fits, quiet, live)
	e.names.add()
	e.filter.back(e.tell)
	e.names.finish()
	e.names.guess(e.filter)
	e.glance.prove(e.names)
	if e.second != nil {
		e.second.hear(fits, quiet, change, tuning)
	}
}

// table is how much each note speaks for a major chord and for a minor one: 12 notes from the root
// up, the same 12 in the bass, and last what the chord has before any sound.
type table [2][numbers + 1]float64

// scoreWith says how well each chord fits the numbers of a frame, as logarithms. It's one table,
// turned to 12 roots.
func scoreWith(t *table, heard *[numbers]float64, out *[chords]float64) {
	most := math.Inf(-1)
	for third := range 2 {
		row := &t[third]
		for root := range 12 {
			sum := row[numbers]
			for i := range 12 {
				class := (i + root) % 12
				sum += row[i]*heard[class] + row[12+i]*heard[12+class]
			}
			out[third*12+root] = sum
			most = max(most, sum)
		}
	}
	var all float64
	for _, value := range out {
		all += math.Exp(value - most)
	}
	for i := range out {
		out[i] -= most + math.Log(all)
	}
}

// Beat is a beat of a clock. Place counts from 0 at the beginning of a bar, and Meter is how
// many beats the bar has.
type Beat struct {
	At           time.Duration
	Place, Meter int
}

// State is what the Ear knows at one place of the sound. A caller keeps one and gives it to At
// again, so nothing is allocated.
type State struct {
	// Beat is the length of a beat, and 0 when it's unknown.
	Beat time.Duration

	// Alone says that somebody plays one note at a time. Then there's no name, and Sounds is false.
	// It's only known at the newest place of an Ear without a delay.
	Alone bool

	// Now is the chord that sounds. Sounds is false in silence. When something sounds without a
	// name, Now.Sure is false.
	Sounds bool
	Now    Heard

	// Next is the chord after it, and To isn't set. HasNext is false when the Ear can't say.
	HasNext bool
	Next    Heard

	// Past has the chords before Now, the oldest first.
	Past []Heard

	// Form is there when the sound repeats itself for sure.
	HasForm bool
	Form    Form

	past  [MostHeard]Heard
	forms [MostInForm]Placed
}

func (s *State) reset() {
	s.Beat, s.Sounds, s.Alone, s.HasNext, s.HasForm = 0, false, false, false, false
	s.Now, s.Next = Heard{}, Heard{}
	s.Past = s.past[:0]
	s.Form = Form{Chords: s.forms[:0]}
}

// Heard is a chord with its place in the sound. Sure means that in the songs of our tests, 9 of 10
// such chords were right. For a Next, it was 17 of 20.
type Heard struct {
	Chord    Chord
	From, To time.Duration
	Sure     bool
}

// Form is a stretch of beats that comes again and again. Began is where this pass of it began.
type Form struct {
	Beats, Meter int
	Began        time.Duration
	Chords       []Placed
}

// Placed is a chord of a Form, with the beat on which it begins, from 0.
type Placed struct {
	Chord Chord
	Beat  int
}

// Third says which third a chord has.
type Third uint8

const (
	// NoThird is a chord whose third nobody heard clearly. Its name has a 5, as A5.
	NoThird Third = iota
	Major
	Minor
)

// Chord is a chord as people write it over a song. Root is from 0 for C to 11 for B.
type Chord struct {
	Root  int
	Third Third
}

// Name is the name that midi-operator/chord writes and reads, such as Am, F#, or A5.
func (c Chord) Name() string { return names[c.Third%3][((c.Root%12)+12)%12] }

// names is made once, so that a name costs nothing later.
var names = func() (all [3][12]string) {
	for third, steps := range [3]int{NoThird: 0, Major: 4, Minor: 3} {
		for root := range 12 {
			all[third][root] = chord.Chord{Bass: root, Root: root, Third: steps, Fifth: 7}.Name()
		}
	}
	return all
}()
