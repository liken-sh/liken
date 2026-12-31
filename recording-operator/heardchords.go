package main

// The chords that somebody plays on the keyboard, for the loop. The names come from the
// code that the bass uses for a hand, so both hear the same chord.

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/studio-operator/studio"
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

	// chordHeld is how long keys have to be down together for the live view, which has no bars
	// to compare them with. Two notes of a melody overlap for a shorter time.
	chordHeld = 150 * time.Millisecond

	// chordsOnLine is how old a key can be that the live view needs. Its line has two chords
	// of the past.
	chordsOnLine = 15 * time.Second
)

// playedKey is a note of a keyboard, with the time that the pedal adds. down means that it
// still sounds.
type playedKey struct {
	port       string
	key        int
	start, end time.Time
	down       bool
}

// keysPlayed returns the notes of the last seconds, without those of drums.
func (b *notebook) keysPlayed(now time.Time) []playedKey {
	at := func(value float64) time.Time { return b.began.Add(fromMilliseconds(value)) }
	var keys []playedKey
	add := func(port string, channel int, note heardNote) {
		if channel == drumsChannel || note.number < 0 || note.number > 127 {
			return
		}
		key := playedKey{port: port, key: note.number, start: at(note.start), end: now, down: note.end == nil}
		if note.end != nil {
			key.end = at(*note.end)
		}
		keys = append(keys, key)
	}
	for _, each := range b.past {
		add(each.port, each.channel, each.note)
	}
	for key, held := range b.notes {
		add(key.port, key.channel, held.heardNote)
	}
	return keys
}

// pastNote is a note that is over, and that no line has any more.
type pastNote struct {
	port    string
	channel int
	note    heardNote
}

// remember keeps a note for the chords, and forgets the old ones.
func (b *notebook) remember(note pastNote, now time.Time) {
	oldest := milliseconds(now.Add(-rememberedNotes).Sub(b.began))
	b.past = slices.DeleteFunc(b.past, func(p pastNote) bool { return *p.note.end < oldest })
	b.past = append(b.past, note)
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

// chordsOfKeys returns the chords of an instrument from the keys that play it. Keys that are
// down together for a while are a chord, and everything else sounds without a name.
func chordsOfKeys(input string, keys []playedKey, now time.Time) songChords {
	type move struct {
		at      time.Time
		key, by int
	}
	var moves []move
	for _, each := range keys {
		if end := earlierOf(each.end, now); now.Sub(end) < chordsOnLine {
			moves = append(moves, move{each.start, each.key, 1}, move{end, each.key, -1})
		}
	}
	slices.SortFunc(moves, func(a, b move) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.by, b.by)) })

	heard, down, held := songChords{input: input, keys: func() []playedKey { return keys }}, [128]int{}, pastChord{}
	var stretches []pastChord
	for index, each := range moves {
		down[each.key] += each.by
		until := now
		if index+1 < len(moves) {
			until = moves[index+1].at
		}
		if !until.After(each.at) {
			continue
		}
		var together chord.Keys
		for key, times := range down {
			together[key] = times > 0
		}
		if together.Notes() == 0 {
			held = pastChord{}
			continue
		}
		name := ""
		if found, is := together.Chord(); is && together.Notes() > 1 {
			name = found.Name()
		}
		heard.soundedAt = until
		if last := len(stretches) - 1; last >= 0 && held.to.Equal(each.at) && held.name == name {
			stretches[last].to = until
		} else {
			stretches = append(stretches, pastChord{name, each.at, until})
		}
		held = stretches[len(stretches)-1]
	}
	for index, each := range stretches {
		if each.to.Sub(each.from) < chordHeld {
			each.name = ""
		}
		switch playing := index == len(stretches)-1 && each.to.Equal(now); {
		case playing:
			heard.now, heard.from = each.name, each.from
		case each.name != "":
			heard.past = append(heard.past, each)
		}
	}
	return heard
}

// notesOf returns the keys that play an instrument, and false when none of its keyboards is
// there. Its chords come from its sound then.
func (c *control) notesOf(from *studio.Studio, instrument string, now time.Time) (keys []playedKey, there bool) {
	current, err := from.CurrentInstruments()
	if err != nil || c.notes == nil {
		return nil, false
	}
	var ports []string
	for _, port := range heardPorts(current) {
		if slices.Contains(port.plays, instrument) {
			ports = append(ports, port.request)
		}
	}
	c.notes.read(func(book *notebook) {
		if there, _ = book.connected(ports); there {
			keys = slices.DeleteFunc(book.keysPlayed(now), func(k playedKey) bool { return !slices.Contains(ports, k.port) })
		}
	})
	return keys, there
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

// isThere reports whether anybody hears the input, also while nobody plays.
func (c songChords) isThere(now time.Time) bool {
	return c.keys != nil || !c.heardAt.IsZero() && now.Sub(c.heardAt) < chordsSilence
}

// within names the chord of an input in a time, and returns how long it sounded then. For keys,
// that is certain at once. The chord finder needs a while for a new chord, and then says when it
// began.
func (c songChords) within(from, to, now time.Time) (string, time.Duration) {
	if c.keys != nil {
		return chordIn(c.keys(), from, to)
	}
	lasted := map[string]time.Duration{}
	for _, each := range c.played(now) {
		if during := earlierOf(each.to, to).Sub(later(each.from, from)); during > 0 {
			lasted[each.name] += during
		}
	}
	name, longest := longest(lasted)
	if longest < to.Sub(from)/4 {
		return "", 0
	}
	return name, longest
}

// areThere reports whether anybody hears one of the inputs.
func (h heardChords) areThere(now time.Time) bool {
	return slices.ContainsFunc(h, func(c songChords) bool { return c.isThere(now) })
}

// within returns the chord of the first input that had one in a time. A chord that only rings
// on from the time before counts when no other input has one.
func (h heardChords) within(from, to, now time.Time) (name string, lasted time.Duration) {
	for _, each := range h {
		found, during := each.within(from, to, now)
		if during > to.Sub(from)/3 {
			return found, during
		}
		if name == "" {
			name, lasted = found, during
		}
	}
	return name, lasted
}

func (h heardChords) names() string {
	var names []string
	for _, each := range h {
		names = append(names, each.input)
	}
	if last := len(names) - 1; last > 0 {
		return strings.Join(names[:last], ", ") + " or " + names[last]
	}
	return strings.Join(names, "")
}
