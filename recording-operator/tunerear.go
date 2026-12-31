package main

// What the tuner hears in the sound of one audio interface. It has only the
// last quarter of a second of each channel in memory. Nothing here waits for
// anything.

import (
	"cmp"
	"encoding/binary"
	"math"
	"slices"
)

const (
	// The ear takes the sound in blocks of 50 ms, which is also how often the
	// screen can get a line.
	blocksPerSecond = 20

	// listenedChannels is how many channels the detector looks at. The others
	// cost almost nothing.
	listenedChannels = 3

	// levelBlocks is how much sound decides which channels are the loudest,
	// and preferred is what a channel that shows its pitch counts more, in decibels.
	// Two channels that are almost as loud then don't take turns.
	levelBlocks = 4
	preferred   = 6.0

	// echoBlocks is how long the note of a louder channel can still sound in
	// another microphone, after the player went on to the next one.
	echoBlocks = 5

	// sameNote is how many cents the same note can differ between two
	// microphones.
	sameNote = 60.0
)

// tunerEar follows the pitch of some channels of an interface.
type tunerEar struct {
	detector *pitchDetector
	stride   int
	channels []*earChannel
}

type earChannel struct {
	// place is where the channel is in each frame, from 0.
	place  int
	sound  []int16
	powers [levelBlocks]float64
	level  float64
	track  pitchTrack
	// recent has the pitch of the last blocks, and zero for one without any.
	recent [echoBlocks]float64
	// shown means that the last result had the pitch of this channel, and several that the
	// pitch was the one of a chord, which nobody plays.
	shown, several bool
}

// newTunerEar returns an ear for the channels with these numbers, which count
// from 1.
func newTunerEar(format waveFormat, numbers []int) *tunerEar {
	e := &tunerEar{detector: newPitchDetector(format.rate), stride: format.channels}
	for _, number := range numbers {
		e.channels = append(e.channels, &earChannel{place: number - 1, sound: make([]int16, e.detector.window())})
	}
	return e
}

// hear takes one block of interleaved samples. It returns the pitch of each
// channel, zero for one without any, and whether somebody holds a note.
func (e *tunerEar) hear(block []byte) (pitches []float64, plays bool) {
	for _, each := range e.channels {
		each.take(block, e.stride)
	}
	loudest := slices.Clone(e.channels)
	slices.SortStableFunc(loudest, func(a, b *earChannel) int { return cmp.Compare(b.rank(), a.rank()) })
	for place, each := range loudest {
		hertz := 0.0
		if place < listenedChannels && each.level >= quietestNote {
			hertz, _ = e.detector.detect(each.sound)
		}
		if hertz > 0 {
			each.several = e.detector.several(hertz)
		}
		each.track.hear(hertz)
		copy(each.recent[1:], each.recent[:])
		each.recent[0] = each.track.hertz
	}
	pitches = make([]float64, len(e.channels))
	for place, each := range loudest {
		each.shown = each.track.hertz > 0 && !slices.ContainsFunc(loudest[:place], each.echoes)
		if !each.shown {
			continue
		}
		pitches[slices.Index(e.channels, each)] = each.track.hertz
		plays = plays || each.track.holds() && each.level >= soundStarts
	}
	return pitches, plays
}

// several says for each channel whether its last pitch was the one of a chord.
func (e *tunerEar) several() []bool {
	several := make([]bool, len(e.channels))
	for index, each := range e.channels {
		several[index] = each.shown && each.several
	}
	return several
}

// take adds the samples of one channel.
func (c *earChannel) take(block []byte, stride int) {
	frames := len(block) / (2 * stride)
	kept := copy(c.sound, c.sound[min(frames, len(c.sound)):])
	fresh := c.sound[kept:]
	block = block[(frames-len(fresh))*2*stride:]
	sum, squares := int64(0), int64(0)
	for index := range fresh {
		sample := int16(binary.LittleEndian.Uint16(block[2*(index*stride+c.place):]))
		fresh[index] = sample
		sum += int64(sample)
		squares += int64(sample) * int64(sample)
	}
	count := float64(len(fresh))
	mean := float64(sum) / count
	copy(c.powers[1:], c.powers[:])
	c.powers[0] = (float64(squares)/count - mean*mean) / (fullScale * fullScale)
	power := 0.0
	for _, each := range c.powers {
		power += each / levelBlocks
	}
	c.level = decibels(power)
}

func (c *earChannel) rank() float64 {
	if c.shown {
		return c.level + preferred
	}
	return c.level
}

// echoes reports whether a channel has the note of a louder one, or an octave
// of it. A microphone also hears the instrument next to it.
func (c *earChannel) echoes(louder *earChannel) bool {
	return slices.ContainsFunc(louder.recent[:], func(hertz float64) bool {
		if hertz == 0 {
			return false
		}
		octaves := math.Log2(c.track.hertz / hertz)
		return math.Abs(octaves-math.Round(octaves))*1200 <= sameNote
	})
}
