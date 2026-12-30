package main

// The chords that somebody plays on the keyboard, for the loop. The names come from the
// code that the bass uses for a hand, so both hear the same chord.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

const (
	// rememberedNotes is how long a note that is over stays here. Half a bar at the
	// slowest tempo is shorter.
	rememberedNotes = 30 * time.Second

	// drumsChannel is the channel of the drums in General MIDI. They have no chord.
	drumsChannel = 10

	// surelyHeld is how long a chord has to sound until the page names it, so that the
	// fingers of one chord don't show three.
	surelyHeld = 80 * time.Millisecond
)

// playedKey is a note of a keyboard, with the time that the pedal adds. down means that it
// still sounds.
type playedKey struct {
	key        int
	start, end time.Time
	down       bool
}

// keysPlayed returns the notes of the last seconds, without those of drums.
func (b *notebook) keysPlayed(now time.Time) []playedKey {
	at := func(value float64) time.Time { return b.began.Add(fromMilliseconds(value)) }
	var keys []playedKey
	add := func(channel int, note heardNote) {
		if channel == drumsChannel || note.number < 0 || note.number > 127 {
			return
		}
		key := playedKey{key: note.number, start: at(note.start), end: now, down: note.end == nil}
		if note.end != nil {
			key.end = at(*note.end)
		}
		keys = append(keys, key)
	}
	for _, each := range b.past {
		add(each.channel, each.note)
	}
	for key, held := range b.notes {
		add(key.channel, held.heardNote)
	}
	return keys
}

// pastNote is a note that is over, and that no line has any more.
type pastNote struct {
	channel int
	note    heardNote
}

// remember keeps a note for the chords, and forgets the old ones.
func (b *notebook) remember(channel int, note heardNote, now time.Time) {
	oldest := milliseconds(now.Add(-rememberedNotes).Sub(b.began))
	b.past = slices.DeleteFunc(b.past, func(p pastNote) bool { return *p.note.end < oldest })
	b.past = append(b.past, pastNote{channel, note})
}

// anyConnected reports whether a keyboard is there.
func (b *notebook) anyConnected() bool {
	return slices.ContainsFunc(b.ports, func(p heardPortNotes) bool { return p.Connected })
}

// keysNow returns the notes that somebody played, and nil without a keyboard.
func (c *control) keysNow(now time.Time) func() []playedKey {
	there := false
	if c.notes != nil {
		c.notes.read(func(book *notebook) { there = book.anyConnected() })
	}
	if !there {
		return nil
	}
	return func() (keys []playedKey) {
		c.notes.read(func(book *notebook) { keys = book.keysPlayed(now) })
		return keys
	}
}

// chordIn names the chord that somebody held for most of a time, and returns how long
// that was. The name is empty when there was none.
//
// Notes have to sound together, because one after the other is a melody. Three together say
// more than two. Two of them count when they sound for a good part of the time, or when
// hardly a note was alone: in a melody, a note often begins before the last one ends.
func chordIn(keys []playedKey, from, to time.Time) (string, time.Duration) {
	var edges []time.Time
	var within []playedKey
	for _, each := range keys {
		if !each.start.Before(to) || !each.end.After(from) {
			continue
		}
		within = append(within, each)
		edges = append(edges, later(each.start, from), earlierOf(each.end, to))
	}
	slices.SortFunc(edges, time.Time.Compare)

	// Each name has the time that it sounded.
	pairs, chords, alone := map[string]time.Duration{}, map[string]time.Duration{}, time.Duration(0)
	for index := 1; index < len(edges); index++ {
		begin, end := edges[index-1], edges[index]
		if !end.After(begin) {
			continue
		}
		var down chord.Keys
		for _, each := range within {
			if !each.start.After(begin) && !each.end.Before(end) {
				down[each.key] = true
			}
		}
		found, is := down.Chord()
		switch notes := down.Notes(); {
		case notes == 1:
			alone += end.Sub(begin)
		case is && notes == 2:
			pairs[found.Name()] += end.Sub(begin)
		case is:
			chords[found.Name()] += end.Sub(begin)
		}
	}
	whole := to.Sub(from)
	if name, lasted := longest(chords); lasted >= whole/10 || lasted >= surelyHeld {
		return name, lasted
	}
	pair, together := longest(pairs)
	if together >= surelyHeld && (together >= whole/4 || together >= alone) {
		return pair, together
	}
	return "", 0
}

// longest returns the name with the most time. Of two with the same time, it's the first
// one in the alphabet, so that the page doesn't jump between them.
func longest(held map[string]time.Duration) (string, time.Duration) {
	best := ""
	for name, lasted := range held {
		if best == "" || lasted > held[best] || lasted == held[best] && name < best {
			best = name
		}
	}
	return best, held[best]
}

func earlierOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
