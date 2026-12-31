package main

// The pitch of one channel, from its samples. Nothing here does any I/O.
//
// The detector works in two steps. The first one finds the period of the
// sound (period.go). It hears the right octave also when the fundamental is
// weak, but it is too coarse for a tuner: another string that still rings
// moves the period by many cents. So the second step measures each of the
// lowest partials alone. The phase of a partial moves on between two moments,
// and that gives its frequency to a fraction of a cent.

import (
	"math"
	"math/cmplx"
	"slices"
	"time"
)

const (
	// The low B of a five-string bass is 30.87 Hz, and a high C of a trumpet
	// or a violin 2093 Hz. The limits leave room for one that is off.
	lowestPitch  = 29.5
	highestPitch = 2200.0

	// pitchRate is the lowest sample rate that the detector works at.
	pitchRate = 8000

	// pitchSpan is how much sound the detector needs for the lowest note.
	pitchSpan = 256 * time.Millisecond

	// fullScale is the highest value of a sample.
	fullScale = 32768

	// quietestNote is in dBFS. The noise of a preamplifier is below it.
	quietestNote = -55.0

	// steepestFall is in decibels for each fallSpan. The tail of a drum falls
	// faster than any open string.
	steepestFall = 5.0
	fallSpan     = 64 * time.Millisecond

	// countedPartials is how many partials the pitch is made of.
	countedPartials = 5

	// highestPartial is in hertz. The low-pass filter weakens what is above
	// it.
	highestPartial = 3000.0

	// faintestPartial is relative to the strongest one.
	faintestPartial = 0.05

	// highestStiffness is half of the inharmonicity of a very stiff string,
	// and stiffnessDoubt keeps a doubtful line flat.
	highestStiffness = 0.0002
	stiffnessDoubt   = 10.0
)

// pitchDetector finds one pitch in a window of samples. It keeps its buffers
// between two calls, so only one goroutine can use it.
type pitchDetector struct {
	rate    float64
	factor  int
	lowPass []float64
	looks   []look

	// sound has the samples at the lower rate, and between has the ones half
	// a step later. Its older part is empty, because only the search for a
	// short period needs them.
	sound   []float64
	between []float64
	repeat  []float64

	// raw is the window as it came.
	raw []float64
}

// newPitchDetector returns a detector for samples at a rate in hertz.
func newPitchDetector(rate int) *pitchDetector {
	factor := max(2, 2*(rate/(2*pitchRate)))
	d := &pitchDetector{rate: float64(rate) / float64(factor), factor: factor, lowPass: lowPass(factor)}
	d.sound = make([]float64, d.samples(pitchSpan))
	d.between = make([]float64, len(d.sound))
	d.repeat = make([]float64, fineLags+int(d.rate/lowestPitch)+2)
	d.raw = make([]float64, d.window())
	for _, length := range []time.Duration{48, 64, 96, 128, 192} {
		d.looks = append(d.looks, newLook(d.samples(length*time.Millisecond)))
	}
	return d
}

func (d *pitchDetector) samples(span time.Duration) int { return int(d.rate * span.Seconds()) }

// lowPass returns a filter that keeps what is below 3 kHz, and takes away
// what the lower sample rate can't have.
func lowPass(factor int) []float64 {
	taps := make([]float64, 6*factor+1)
	middle, sum := float64(len(taps)-1)/2, 0.0
	for index := range taps {
		at := (float64(index) - middle) / float64(factor)
		taps[index] = 0.5 + 0.5*math.Cos(2*math.Pi*at/7)
		if turn := 0.75 * math.Pi * at; turn != 0 {
			taps[index] *= math.Sin(turn) / turn
		}
		sum += taps[index]
	}
	for index := range taps {
		taps[index] /= sum
	}
	return taps
}

// window returns how many samples detect needs.
func (d *pitchDetector) window() int {
	return (len(d.sound)-1)*d.factor + d.factor/2 + len(d.lowPass)
}

// detect returns the pitch at the end of the samples in hertz, and false when
// they have no single one.
func (d *pitchDetector) detect(samples []int16) (float64, bool) {
	if len(samples) < d.window() {
		return 0, false
	}
	d.load(samples[len(samples)-d.window():])
	level := d.level(0)
	if level < quietestNote || d.level(1)-level > steepestFall {
		return 0, false
	}
	candidates := d.periods()
	if len(candidates) == 0 {
		return 0, false
	}
	hertz, found := d.refine(d.octave(candidates))
	if !found || hertz < lowestPitch || hertz > highestPitch || isMains(hertz) {
		return 0, false
	}
	return hertz, true
}

// load takes the samples at the lower rate, without their mean.
func (d *pitchDetector) load(samples []int16) {
	for index, sample := range samples {
		d.raw[index] = float64(sample) / fullScale
	}
	mean := 0.0
	for index := range d.sound {
		d.sound[index] = dot(d.lowPass, d.raw[index*d.factor:])
		mean += d.sound[index]
	}
	mean /= float64(len(d.sound))
	for index := range d.sound {
		d.sound[index] -= mean
	}
	for index := len(d.sound) - d.samples(shortSpan) - fineLags; index < len(d.between); index++ {
		d.between[index] = dot(d.lowPass, d.raw[index*d.factor+d.factor/2:]) - mean
	}
}

// dot returns the sum of the products of a with the start of b. The detector
// spends much of its time here, and several products in each step are faster.
func dot(a, b []float64) float64 {
	var s0, s1, s2, s3 float64
	for len(a) >= 8 {
		x, y := (*[8]float64)(a), (*[8]float64)(b)
		s0 += x[0]*y[0] + x[4]*y[4]
		s1 += x[1]*y[1] + x[5]*y[5]
		s2 += x[2]*y[2] + x[6]*y[6]
		s3 += x[3]*y[3] + x[7]*y[7]
		a, b = a[8:], b[8:]
	}
	for index := range a {
		s0 += a[index] * b[index]
	}
	return s0 + s1 + s2 + s3
}

// level returns the level of one fallSpan in dBFS, counted from the newest.
func (d *pitchDetector) level(before int) float64 {
	length := d.samples(fallSpan)
	end := len(d.sound) - before*length
	span := d.sound[end-length : end]
	return decibels(dot(span, span) / float64(length))
}

// decibels returns the level of a mean power.
func decibels(power float64) float64 { return 10 * math.Log10(power+1e-15) }

// refine returns the pitch of the partials near multiples of hertz.
//
// Partial n of a stiff string is sharp by a share that grows with n*n-1. So
// the pitch is where a line through the partials begins. A partial counts by
// its power and by how precisely it gives the pitch.
func (d *pitchDetector) refine(hertz float64) (float64, bool) {
	var partials [countedPartials]partial
	strongest := 0.0
	look := d.lookFor(hertz)
	for index := range partials {
		if at := hertz * float64(index+1); at < highestPartial {
			partials[index] = d.partial(at, look)
			strongest = max(strongest, partials[index].strength)
		}
	}
	var weights, x, y, xx, xy float64
	for index, each := range partials {
		number := float64(index + 1)
		if each.strength == 0 || each.strength < faintestPartial*strongest || !each.near(hertz*number, 0.045) {
			continue
		}
		weight := math.Pow(each.strength*number/strongest, 2)
		if nearMains(each.hertz, 6) {
			// Its hum pulls the partial.
			weight /= 10
		}
		sharp, off := number*number-1, each.hertz/number/hertz-1
		weights += weight
		x += weight * sharp
		y += weight * off
		xx += weight * sharp * sharp
		xy += weight * sharp * off
	}
	if weights == 0 {
		return 0, false
	}
	stiffness := (xy - x*y/weights) / (xx - x*x/weights + stiffnessDoubt*weights)
	stiffness = max(0, min(highestStiffness, stiffness))
	return hertz * (1 + (y-stiffness*x)/weights), true
}

// lowestString is how much weaker than its strongest partial the pitch itself is at most when
// one string or one pipe sounds, as a ratio. The low notes of a trumpet have a third of it.
const lowestString = 0.05

// several reports whether the pitch of detect is one that nobody plays. The strings of a
// chord repeat together after the time of a much lower note, and the detector finds that one:
// C, E, and G in the middle of a guitar repeat like a C two octaves below. No partial is there.
func (d *pitchDetector) several(hertz float64) bool {
	look := d.lookFor(hertz)
	strongest := 0.0
	for number := 1; number <= countedPartials; number++ {
		if at := hertz * float64(number); at < highestPartial {
			strongest = max(strongest, d.partial(at, look).strength)
		}
	}
	return d.partial(hertz, look).strength < lowestString*strongest
}

// look is how partial measures: with two Hann windows that start far samples
// apart, and a third one that says how many turns the phase made between
// them.
type look struct {
	length, near, far int
	// weights has what each of the three windows takes of each sample.
	weights [][3]float64
}

func newLook(length int) look {
	l := look{length: length, near: length / 12, far: length / 3}
	l.weights = make([][3]float64, length+l.far)
	for index := range length {
		weight := 0.5 - 0.5*math.Cos(2*math.Pi*(float64(index)+0.5)/float64(length))
		l.weights[index][0], l.weights[index+l.near][1], l.weights[index+l.far][2] = weight, weight, weight
	}
	return l
}

// lookFor returns the shortest look that keeps the partials of a pitch, and
// the string next to it, apart. That is 8 periods. A longer one would hide
// the vibrato of a player.
func (d *pitchDetector) lookFor(hertz float64) look {
	for _, each := range d.looks {
		if float64(each.length) >= 8*d.rate/hertz {
			return each
		}
	}
	return d.looks[len(d.looks)-1]
}

// partial is one frequency of a sound. Its strength is only comparable with
// another one of the same look.
type partial struct{ hertz, strength float64 }

// near reports whether the partial is the one that was expected. A place
// between two partials has the frequency of the stronger one.
func (p partial) near(expected, share float64) bool {
	return math.Abs(p.hertz-expected) < share*expected
}

// partial measures the newest sound around a frequency.
func (d *pitchDetector) partial(hertz float64, l look) partial {
	turn := cmplx.Rect(1, -2*math.Pi*hertz/d.rate)
	var first, near, far complex128
	angle := complex(1, 0)
	for index, sample := range d.sound[len(d.sound)-len(l.weights):] {
		weights := &l.weights[index]
		x, y := real(angle)*sample, imag(angle)*sample
		first += complex(x*weights[0], y*weights[0])
		near += complex(x*weights[1], y*weights[1])
		far += complex(x*weights[2], y*weights[2])
		angle *= turn
	}
	coarse := cmplx.Phase(near*cmplx.Conj(first)) / float64(l.near)
	fine := cmplx.Phase(far*cmplx.Conj(first)) / float64(l.far)
	whole := 2 * math.Pi / float64(l.far)
	fine += whole * math.Round((coarse-fine)/whole)
	return partial{hertz: hertz + fine*d.rate/(2*math.Pi), strength: cmplx.Abs(first) + cmplx.Abs(far)}
}

// isMains reports whether a pitch is the hum of the mains or of one of its
// two next harmonics. An amplifier that is left on can hum as loud as somebody
// plays, so the level says nothing. At the usual pitches of A4, no note in tune
// is this close to one of them.
func isMains(hertz float64) bool {
	return slices.ContainsFunc([]float64{50, 60, 100, 120, 150, 180}, func(hum float64) bool { return math.Abs(hertz-hum) <= 0.3 })
}

func nearMains(hertz, distance float64) bool {
	return math.Abs(hertz-50) < distance || math.Abs(hertz-60) < distance
}
