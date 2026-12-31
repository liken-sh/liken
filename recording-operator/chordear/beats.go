package chordear

import "time"

const (
	// A chord that changes on a beat is clear in the sound this many frames later. A strum takes
	// time, and the windows have to fill.
	clearAfter = 2

	// freeChange is the chance that a chord changes in a frame when no clock runs: once in 3 s.
	freeChange = 0.03

	// The same for a clock, on the first beat of a bar, in the middle of one, and on the other
	// beats. Most music changes there, in this order. betweenBeats leaves room for a chord that
	// somebody plays early.
	onBar        = 0.6
	onMiddle     = 0.25
	onOther      = 0.03
	betweenBeats = 0.002

	// kept is how many beats are remembered.
	kept = 64
)

// beats are the last ones and the next ones of a clock.
type beats struct {
	ring  [kept]Beat
	count int
}

func (b *beats) reset() { b.count = 0 }

func (b *beats) add(beat Beat) {
	if b.count > 0 && beat.At <= b.at(b.count-1).At {
		return
	}
	b.ring[b.count%kept] = beat
	b.count++
}

func (b *beats) at(i int) *Beat { return &b.ring[i%kept] }

func (b *beats) first() int { return max(0, b.count-kept) }

// change is the chance that a new chord is heard first in this frame.
func (b *beats) change(frame int) float64 {
	if b.count == 0 {
		return freeChange
	}
	for i := b.count - 1; i >= b.first(); i-- {
		beat := b.at(i)
		switch at := frameOf(beat.At) + clearAfter; {
		case at > frame:
			continue
		case at < frame:
			if i == b.count-1 && frame-at > 30 {
				return freeChange // The clock is silent for 3 s.
			}
			return betweenBeats
		case beat.Place == 0:
			return onBar
		case beat.Meter%2 == 0 && beat.Place == beat.Meter/2:
			return onMiddle
		default:
			return onOther
		}
	}
	return betweenBeats
}

// length is how long a beat is, from the last two.
func (b *beats) length() time.Duration {
	if b.count < 2 {
		return 0
	}
	return b.at(b.count-1).At - b.at(b.count-2).At
}

// nearest is the beat closest to a time, also beyond those that are known.
func (b *beats) nearest(to time.Duration) time.Duration {
	length := b.length()
	if length <= 0 {
		return to
	}
	last := b.at(b.count - 1).At
	return last + (to - last + time.Duration(sign(to-last))*length/2).Truncate(length)
}

func sign(of time.Duration) int {
	if of < 0 {
		return -1
	}
	return 1
}

const frameTime = time.Second * hop / earRate

// frameOf is the frame that ends nearest to a time.
func frameOf(at time.Duration) int { return int((at+frameTime/2)/frameTime) - 1 }
