package chordear

import (
	"cmp"
	"math"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

const (
	// revised is how many frames the second hearing goes back, 10 s. The splitter is 6 to 8 s
	// late, and a hearing can be a second old when somebody reads it. When the splitter is later
	// than that, what a player hears is final, and nothing else changes.
	revised = 100

	// revisedEvery is how many frames lie between two second hearings.
	revisedEvery = 10

	// farBack is from where on the second hearing knows a place better than the first one. A net
	// needs some seconds of what follows.
	farBack = 5 * time.Second

	// leastChance keeps a net that is wrong but certain from ruling a chord out.
	leastChance = 1e-3
)

// Net is a chordnet.Net, which says for each tenth of a second how likely each chord is.
type Net interface {
	Tune(semitones float64)
	Hear(sample float32)
	Answer()
	Chances(step int, out *[chordnet.Chances]float32) bool
	Restart()

	// Weights says how much the arithmetic counts and how much the net, where there are both.
	Weights() (arithmetic, net float64)

	// Sounds is how likely a root has to be for the net, so that a chord sounds at all. 0 is no
	// limit.
	Sounds() float64

	// Sure has the limits for what is sure with this net. 0 is the usual one.
	Sure() chordnet.Sure
}

// secondHearing hears the last seconds again and again, with all that a net says about them by
// then. It's for a person who hears the sound some seconds after the Ear.
type secondHearing struct {
	net     Net
	convert *resampler
	take    func(float32)

	// on says whether the net hears the sound, and began is the first frame that it heard.
	wanted, on bool
	ended      bool
	began      int

	frames [revised + revisedEvery]frame
	count  int
	filter *filter
	names  *timeline

	chances [chordnet.Chances]float32
	tell    func(int, *[states]float64)
}

// frame is what the arithmetic found in a tenth of a second.
type frame struct {
	fits   [chords]float64
	quiet  bool
	change float64
}

func newSecondHearing(rate int, net Net) *secondHearing {
	s := &secondHearing{net: net, convert: newResampler(rate, chordnet.Rate), filter: newFilter(revised), names: newTimeline(revised)}
	s.names.limits = limitsOf(net.Sure())
	s.take, s.tell = net.Hear, s.names.revise
	return s
}

func (s *secondHearing) reset() {
	s.on, s.ended, s.count = false, false, 0
	s.filter.reset()
	s.names.reset()
}

// hear takes the next frame. The net only begins between two of them.
func (s *secondHearing) hear(fits *[chords]float64, quiet bool, change, tuning float64) {
	s.frames[s.count%len(s.frames)] = frame{*fits, quiet, change}
	s.count++
	s.net.Tune(tuning)
	if s.count%revisedEvery == 0 {
		s.again()
	}
	if s.wanted == s.on {
		return
	}
	if s.on = s.wanted; s.on {
		s.began = s.count
		s.convert.reset()
		s.net.Restart()
	}
}

// end hears the last seconds once more. All that the net will ever say is there now, and what a
// person has heard already keeps its name.
func (s *secondHearing) end() {
	if s.on && !s.ended {
		s.again()
		s.ended = true
	}
}

// limitsOf takes the usual limits where a net has none.
func limitsOf(own chordnet.Sure) chordnet.Sure {
	own.Root, own.Third, own.Lately = cmp.Or(own.Root, sureOfRoot), cmp.Or(own.Third, sureOfThird), cmp.Or(own.Lately, sureLately)
	next := chordnet.SureNext{Lately: own.Lately, Longer: own.Longer}
	if own.Next != nil {
		next = *own.Next
	}
	next.Root = cmp.Or(next.Root, own.Root)
	own.Next = &next
	return own
}

// again goes forward over the last seconds from what the filter believed before them, and then
// back once.
func (s *secondHearing) again() {
	if s.on {
		s.net.Answer()
	}
	first := max(s.count-revised, 0)
	s.filter.rewind(first)
	for number := first; number < s.count; number++ {
		one := s.frames[number%len(s.frames)]
		if s.on {
			one.quiet = s.mix(number, &one.fits) || one.quiet
		}
		s.filter.hear(&one.fits, one.quiet, one.change)
	}
	for s.names.count < s.count {
		s.names.add()
	}
	s.filter.back(s.tell)
	s.names.finish()
	s.names.guess(s.filter)
}

// mix adds what the net says about a frame, and reports whether the net hears no chord in it. The
// arithmetic can be sure of one in drums, whose kick has a pitch. The arithmetic is late by a frame.
func (s *secondHearing) mix(number int, fits *[chords]float64) (quiet bool) {
	if !s.net.Chances(number-s.began-1, &s.chances) {
		return false
	}
	var most float32
	for root := range chords / 2 {
		most = max(most, s.chances[root]+s.chances[root+chords/2])
	}
	arithmetic, net := s.net.Weights()
	for chord := range fits {
		fits[chord] = arithmetic/trust*fits[chord] + net*math.Log(float64(s.chances[chord])+leastChance)
	}
	return float64(most) < s.net.Sounds()
}

// knows says whether a place is one that the second hearing can say something about, when the
// first one has heard this many frames.
func (s *secondHearing) knows(heard int, place time.Duration) bool {
	return s.on && s.names.count > 0 && (s.ended || time.Duration(heard)*frameTime-place >= farBack)
}
