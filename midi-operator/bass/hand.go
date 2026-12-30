package main

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

const (
	// settling is how long after its last key a chord is complete. The fingers
	// of one chord land some milliseconds apart.
	settling = 20 * time.Millisecond

	// naming is the same for keys that came from the bottom up and are a chord
	// already, unless the next key is likely to change its root.
	naming = 8 * time.Millisecond

	// lifting is how long after a new chord a key of the last one can still go
	// up, and be no part of the new one. People move from C to A minor with one
	// finger, and lift the other a little late.
	lifting = 150 * time.Millisecond

	// reach is how many half steps one finger moves from a chord to the next
	// one, at most. The keys of a melody are further from the chord below it.
	reach = 5

	// rolling is the longest time between two fingers of a chord that somebody
	// rolls up, and uneven is how many times longer than the others one can be.
	// Hands put the keys of a chord down a little apart, and a melody follows.
	rolling = 150 * time.Millisecond
	uneven  = 2

	drumChannel = 9 // channel 10
)

// A hand is what somebody holds on the keyboard. Only a key that goes down
// starts a new chord, because fingers leave a chord one at a time.
type hand struct {
	channel byte // the one to listen to, from 0 to 15, or anyChannel
	message [2]byte
	length  int

	down    [128]uint16   // the channels on which each key is down
	struck  chord.Keys    // the keys of the newest chord, also after they went up
	last    time.Time     // when the last key went down
	climb   chord.Keys    // the keys that went down from the bottom up, as in a roll
	first   time.Time     // when the first of them went down
	widest  time.Duration // the longest time between two of them
	changed bool          // The keys may name another chord than found.

	found chord.Chord
	known bool
	held  chord.Keys // the lowest keys that give found its bass note
	began time.Time  // the first of the climb that gave them
}

const anyChannel = 0xFF

// receive takes one byte of the keyboard.
func (h *hand) receive(at time.Time, b byte) {
	switch {
	case b >= 0xF8: // A timing message can come inside of another one.
		return
	case b >= 0x80:
		h.message[0], h.length = b, 1
		return
	case h.length == 0 || h.message[0] >= 0xF0:
		return
	case h.length == 1:
		if kind := h.message[0] & 0xF0; kind == 0xC0 || kind == 0xD0 {
			return // They have one data byte.
		}
		h.message[1], h.length = b, 2
		return
	}
	h.length = 1 // A status byte that repeats is left out.
	status, key := h.message[0], h.message[1]
	on := uint16(1) << (status & 0x0F)
	if h.channel != status&0x0F && (h.channel != anyChannel || status&0x0F == drumChannel) {
		return
	}
	switch kind := status & 0xF0; {
	case kind == 0x90 && b > 0:
		h.press(at, key, on)
	case kind == 0x90, kind == 0x80:
		h.lift(at, key, on)
	case kind == 0xB0 && (key == 120 || key == 123): // all sound off, all notes off
		// The keyboard is gone. Its last chord stays.
		for each := range h.down {
			h.down[each] &^= on
		}
	}
}

func (h *hand) press(at time.Time, key byte, on uint16) {
	climbs := h.climbs(at, key)
	if at.Sub(h.last) > settling {
		h.chord(at) // Nobody may have asked for the last chord yet.
		h.struck = chord.Keys{}
	}
	if climbs {
		h.widest = max(h.widest, at.Sub(h.last))
	} else {
		h.climb, h.first, h.widest = chord.Keys{}, at, 0
	}
	h.struck[key], h.climb[key], h.last, h.changed = true, true, at, true
	h.down[key] |= on
}

// climbs says whether the key can be the next one of a chord that somebody
// rolls up: it comes soon, and above the others, which are all still down. Once
// three notes are a chord, a key that takes much longer than they did is a
// melody.
func (h *hand) climbs(at time.Time, key byte) bool {
	gap, pace := at.Sub(h.last), h.widest
	if h.together() {
		pace = min(pace, settling)
	}
	if gap > rolling || gap > settling && gap > uneven*pace && (h.together() || h.holdsChord()) {
		return false
	}
	for each, is := range h.climb {
		if is && each >= int(key) {
			return false
		}
	}
	return h.holdsClimb()
}

func (h *hand) holdsClimb() bool {
	for key, is := range h.climb {
		if is && h.down[key] == 0 {
			return false
		}
	}
	return true
}

// holdsChord says whether three different notes are down. Some can be from the
// chord before, when a hand moves only one or two fingers.
func (h *hand) holdsChord() bool {
	var down chord.Keys
	for key, channels := range h.down {
		down[key] = channels != 0
	}
	return down.Notes() >= 3
}

// together says whether the newest keys are a chord that went down at once.
func (h *hand) together() bool { return h.struck.Notes() >= 3 }

// rolls says whether somebody rolls up a chord and holds it. Two keys that overlap can be a
// left hand that walks, and a chord after a low key has a beat of its own.
func (h *hand) rolls() bool {
	return h.climb.Notes() >= 3 && !h.together() && h.holdsClimb()
}

func (h *hand) lift(at time.Time, key byte, on uint16) {
	if !h.struck[key] && (at.Sub(h.last) <= lifting && h.moved(key) || h.holdsNew()) {
		h.changed = true
	} else {
		h.chord(at) // The key is still a part of the last chord.
	}
	h.down[key] &^= on
}

// moved says whether a finger can have gone from the key to a new one.
func (h *hand) moved(key byte) bool {
	for each, struck := range h.struck {
		if struck && max(each-int(key), int(key)-each) <= reach {
			return true
		}
	}
	return false
}

// holdsNew says whether two or more keys went down together last, and all are
// still down. They are a new chord and no melody, so a key of the last chord
// that goes up is no part of it, however late.
func (h *hand) holdsNew() bool {
	count := 0
	for key, struck := range h.struck {
		if struck && h.down[key] == 0 {
			return false
		}
		if struck {
			count++
		}
	}
	return count >= 2
}

// complete is when a chord that began to come will be complete, or zero when
// none did.
func (h *hand) complete() time.Time {
	if !h.changed {
		return time.Time{}
	}
	if h.climb.Notes() >= 3 && !h.underMelody() {
		if found, ok := h.named(); ok && !h.canGrow(found) {
			return h.last.Add(naming)
		}
	}
	return h.last.Add(settling)
}

// canGrow says whether the climb is a minor or diminished triad with its root
// at the bottom. One more key above it often makes another chord: with a C on
// top, E G B is C major 7, and E G B flat is C 7. The bass would play the E
// first, and then the C.
func (h *hand) canGrow(found chord.Chord) bool {
	lowest := slices.Index(h.climb[:], true)
	return h.climb.Notes() == 3 && found.Third == 3 && found.Seventh == 0 && lowest%12 == found.Root
}

// chord is the last complete chord.
func (h *hand) chord(now time.Time) (chord.Chord, bool) {
	if h.changed && !now.Before(h.complete()) {
		h.changed = false
		h.take()
	}
	return h.found, h.known
}

func (h *hand) take() {
	found, ok := h.named()
	if !ok {
		return
	}
	// The keys of a melody never become a part of the chord below it.
	if !h.known || !h.underMelody() {
		h.held, h.began = base(h.keys(), found), h.first
	}
	h.found, h.known = found, true
}

// keys are those that are down, and those of the newest chord.
func (h *hand) keys() chord.Keys {
	keys := h.struck
	for key, channels := range h.down {
		keys[key] = keys[key] || channels != 0
	}
	return keys
}

// base is the fewest keys from the bottom up that give the chord its root and
// its bass note. What is above them can be a melody that began with the chord.
// Fewer than three different notes can still grow into another chord.
func base(keys chord.Keys, found chord.Chord) chord.Keys {
	var some chord.Keys
	for key, is := range keys {
		if !is {
			continue
		}
		some[key] = true
		if some.Notes() < 3 {
			continue
		}
		if part, ok := some.Chord(); ok && part.Root == found.Root && part.Bass == found.Bass {
			break
		}
	}
	return some
}

// named is the chord of the keys. A melody above a chord that is still held can
// add a seventh to it, and moves neither its root nor its bass note.
func (h *hand) named() (chord.Chord, bool) {
	keys := h.keys()
	found, ok := keys.Chord()
	if ok && h.known && (found.Root != h.found.Root || found.Bass != h.found.Bass) && h.underMelody() {
		return h.found, true
	}
	return found, ok
}

// underMelody says whether the last chord is still held, and all other keys are
// above it. While somebody still rolls that chord up, they are a part of it.
func (h *hand) underMelody() bool {
	if h.held.Notes() < 3 || h.first.Equal(h.began) {
		return false
	}
	keys, above := h.keys(), true
	for key := len(keys) - 1; key >= 0; key-- {
		if h.held[key] {
			above = false
			if h.down[key] == 0 {
				return false
			}
		} else if keys[key] && !above {
			return false
		}
	}
	return true
}

// guess is the chord at a beat. One that isn't complete counts if it has a
// name with three notes already, because its last key is most likely down.
func (h *hand) guess(now time.Time) (chord.Chord, bool) {
	found, known := h.chord(now)
	if h.changed {
		if early, ok := h.named(); ok && h.notes() >= 3 {
			return early, true
		}
	}
	return found, known
}

func (h *hand) notes() int {
	count := 0
	for key, channels := range h.down {
		if channels != 0 || h.struck[key] {
			count++
		}
	}
	return count
}

// forget drops the chord, unless its keys are still down.
func (h *hand) forget() {
	h.struck, h.changed, h.known = chord.Keys{}, false, false
	h.take()
}
