package main

// The period of a sound, and which octave of it is the pitch. The period
// comes from the normalized square difference function of McLeod and Wyvill
// ("A smarter way to find pitch", 2005).

import (
	"math"
	"time"
)

const (
	// A note lasts for several of its periods, and a vibrato changes the
	// period, so the sound that has to repeat is short except for the lowest
	// notes. They have a period longer than shortPeriod.
	shortPeriod = 16 * time.Millisecond
	shortSpan   = 64 * time.Millisecond
	longSpan    = 128 * time.Millisecond

	// Up to fineLags samples, the search also tries the lags between two
	// samples. The period of the highest note is less than four samples long.
	fineLags = 32

	// clearestPeriod is how much of the sound has to repeat, from 0 to 1. A
	// second string that rings 12 dB down leaves about 0.88.
	clearestPeriod = 0.8

	// A period whose peak has this share of the highest one can be the right
	// one.
	possiblePeriod = 0.8

	// ownShare is how much of the power the partials need that only the lower
	// of two octaves has. A second string that rings 12 dB down has 0.06.
	ownShare = 0.12
)

// lag returns the lag of a place in d.repeat, in samples.
func lag(place int) float64 {
	if place < 2*fineLags {
		return float64(place) / 2
	}
	return float64(place - fineLags)
}

// compare fills a part of d.repeat with how well the newest span of the sound
// agrees with the sound before it, from -1 to 1.
func (d *pitchDetector) compare(from, to int, span time.Duration) {
	length := d.samples(span)
	start := len(d.sound) - length
	newest := d.sound[start:]
	first := d.sound[start-int(lag(from)):][:length]
	fixed, moving := dot(newest, newest), dot(first, first)
	for place := from; place < to; place++ {
		at := start - int(lag(place))
		earlier := d.sound[at:][:length]
		half := place < 2*fineLags && place%2 == 1
		if half {
			earlier = d.between[at-1:][:length]
		}
		d.repeat[place] = 2 * dot(newest, earlier) / (fixed + moving + 1e-20)
		if place >= 2*fineLags || half {
			// The next place is one sample further back.
			moving += d.sound[at-1]*d.sound[at-1] - d.sound[at+length-1]*d.sound[at+length-1]
		}
	}
}

// periods returns the frequencies whose period the sound repeats with, the
// highest first.
func (d *pitchDetector) periods() []float64 {
	long := fineLags + int(d.rate*shortPeriod.Seconds())
	d.compare(0, long, shortSpan)
	d.compare(long, len(d.repeat), longSpan)
	// Each hill above zero has one peak. The first hill is the one of no lag.
	type peak struct{ lag, height float64 }
	var peaks []peak
	inHill, left, best := false, false, 0.0
	for place := 1; place < len(d.repeat)-1; place++ {
		before, here, after := d.repeat[place-1], d.repeat[place], d.repeat[place+1]
		if here <= 0 {
			left, inHill = true, false
			continue
		}
		if !left || here < before || here < after {
			continue
		}
		shift, height := crest(before, here, after)
		found := peak{lag(place) + shift*(lag(place)-lag(place-1)), height}
		best = max(best, height)
		switch {
		case !inHill:
			peaks, inHill = append(peaks, found), true
		case height > peaks[len(peaks)-1].height:
			peaks[len(peaks)-1] = found
		}
	}
	if best < clearestPeriod {
		return nil
	}
	var found []float64
	for _, each := range peaks {
		if hertz := d.rate / each.lag; each.height >= possiblePeriod*best && hertz <= highestPitch*1.02 {
			found = append(found, hertz)
		}
	}
	return found
}

// crest returns where the peak of three samples is, from the one in the
// middle, and how high. It fits a cosine, because the period of a high note is
// only a few samples long and a parabola is then too low.
func crest(before, here, after float64) (shift, height float64) {
	turn := (before + after) / (2 * here)
	if turn >= 1 || turn <= 0 {
		return 0, here
	}
	angle := math.Acos(turn)
	phase := math.Atan((after - before) / (2 * here * math.Sin(angle)))
	return phase / angle, here / math.Cos(phase)
}

// octave chooses between frequencies that are multiples of each other. Two
// strings together, or a string and hum, repeat with a longer period than
// either, so a lower frequency needs strong partials of its own.
func (d *pitchDetector) octave(candidates []float64) float64 {
	// Another string can move the period by half a semitone.
	pitch, found := d.refine(candidates[0])
	if !found {
		return candidates[0]
	}
	for _, times := range []int{2, 3} {
		for pitch*float64(times) <= highestPitch && !d.hasOwnPartials(pitch, times) {
			pitch *= float64(times)
		}
	}
	for _, lower := range candidates[1:] {
		times := math.Round(pitch / lower)
		if times < 2 || times > 5 || math.Abs(pitch/lower-times) > 0.06*times {
			continue
		}
		if d.hasOwnPartials(pitch/times, int(times)) {
			pitch /= times
		}
	}
	return pitch
}

// hasOwnPartials reports whether hertz has partials that times*hertz doesn't
// have, or whether neither has any.
func (d *pitchDetector) hasOwnPartials(hertz float64, times int) bool {
	look := d.lookFor(hertz)
	own, shared := 0.0, 0.0
	for number := 1; number <= countedPartials*times && float64(number)*hertz < highestPartial; number++ {
		if number > 8 && number%times != 0 {
			continue
		}
		at := hertz * float64(number)
		found := d.partial(at, look)
		if !found.near(at, 0.02) {
			continue
		}
		if power := found.strength * found.strength; number%times == 0 {
			shared += power
		} else {
			own += power
		}
	}
	return own >= ownShare*(own+shared)
}
