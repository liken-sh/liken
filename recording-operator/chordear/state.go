package chordear

import "time"

// At writes into s what a person knows who hears the sound at this place. At Heard, that's what
// is known live, and Next is a prediction from what was there before. At an earlier place, as
// when the splitter plays the song later, Next is what the Ear has heard already.
func (e *Ear) At(place time.Duration, s *State) {
	s.reset()
	s.Beat = e.clock.length()
	names := e.names
	if e.second != nil && e.second.knows(e.names.count, place) {
		names = e.second.names
	}
	list := &names.now
	live := list.count - 1
	now, shown := live, live
	for now >= list.first() && list.at(now).from() > place {
		now--
	}
	if now < list.first() {
		return
	}
	if now == live && now > list.first() && !list.at(now).holds() && list.at(now-1).chord != noChord {
		now-- // It can still be a slip, so the name on the screen waits a moment.
		shown--
	}
	for i := max(list.first(), now-MostHeard); i < now; i++ {
		if chord := list.at(i); chord.chord != noChord {
			s.Past = append(s.Past, list.heard(i))
		}
	}
	if chord := list.at(now); chord.chord != noChord {
		s.Sounds, s.Now = true, list.heard(now)
		if now >= shown {
			s.Now.To = 0 // Nobody knows yet.
		}
	}
	if s.Sounds && now >= shown && !names.steady() {
		s.Now.Sure = false
	}
	glanced := false
	if names == e.names && now >= shown {
		if s.Alone = e.alone.now(); s.Alone {
			s.Sounds, s.Now = false, Heard{}
			return
		}
		glanced = e.glanced(s, now, place)
	}
	for i := now + 1; i < list.count; i++ {
		if i == live && !list.at(i).holds() {
			break
		}
		// Another third on the same root is mostly a slip, so it only counts when it's clear.
		if chord := list.at(i); chord.chord != noChord {
			h := list.heard(i)
			h.Sure = list.sureNext(now, i)
			if s.Sounds && h.Chord.Root == s.Now.Chord.Root && !(h.Sure && s.Now.Sure && h.Chord.Third != NoThird && s.Now.Chord.Third != NoThird) {
				continue
			}
			h.To = 0
			s.HasNext, s.Next = true, h
			return
		}
	}
	// A glance can see the chord that was to come before the filter does. Then it's no longer next.
	if guess := &names.past; guess.known && !(glanced && guess.next%12 == s.Now.Chord.Root) {
		s.HasNext, s.Next = true, guess.heard(&e.clock)
		s.Next.From = max(s.Next.From, place+lateBy)
	}
}

// glanced puts the chord of the last strike in place of the one before, until the filter has made up
// its mind. It says whether it did.
func (e *Ear) glanced(s *State, now int, place time.Duration) bool {
	g, list := e.glance, &e.names.now
	struck := time.Duration(g.began) * time.Second / earRate
	if !g.known || !g.believed() || place < struck || place-struck > glanceLasts {
		return false
	}
	if s.Sounds {
		if s.Now.Chord.Root == g.seen.chord%12 || s.Now.From > struck-earlier {
			return false
		}
		if len(s.Past) == MostHeard {
			s.Past = s.past[:copy(s.past[:], s.Past[1:])]
		}
		before := list.heard(now)
		before.To = struck
		s.Past = append(s.Past, before)
	}
	seen := &g.seen
	s.Sounds, s.Now = true, seen.named()
	s.Now.From = struck
	s.Now.Sure = seen.sureRoot(list.limits.Root) && list.clear(list.count-1, list.limits.Lately, list.limits.Longer)
	if !seen.sureThird(list.limits.Third) {
		s.Now.Chord.Third = NoThird
	}
	return true
}

func (s *stretch) from() time.Duration { return timeOf(s.first) }

// heard is a chord as a person reads it.
func (h *history) heard(i int) Heard {
	s := h.at(i)
	out := s.named()
	out.Sure = h.clear(i, h.limits.Lately, h.limits.Longer) && s.sureRoot(h.limits.Root)
	if !s.sureThird(h.limits.Third) {
		out.Chord.Third = h.thirdOf(i)
	}
	return out
}

// thirdOf is the third that the same root had whenever it was clear, because songs come back to
// their chords. When it had both, or was clear only once, the name has no third.
func (h *history) thirdOf(i int) Third {
	var times [Minor + 1]int
	for before := i - 1; before >= max(h.first(), i-MostHeard); before-- {
		if s := h.at(before); s.chord != noChord && s.chord%12 == h.at(i).chord%12 && s.sureRoot(h.limits.Root) && s.sureThird(h.limits.Third) {
			times[s.named().Chord.Third]++
		}
	}
	switch {
	case times[Major] > 1 && times[Minor] == 0:
		return Major
	case times[Minor] > 1 && times[Major] == 0:
		return Minor
	}
	return NoThird
}

func (s *stretch) sureRoot(limit float64) bool { return s.root >= limit*float64(s.frames()) }

// sureThird is about the third alone, whatever the root is.
func (s *stretch) sureThird(limit float64) bool { return s.name >= limit*s.root }

// holds says whether a chord that has just begun is worth showing: after a moment when it's
// clear, and after a longer one in any case.
func (s *stretch) holds() bool {
	frames := s.frames()
	return frames >= unclearHolds || frames >= clearHolds && s.root >= clearRoot*float64(frames)
}

// named is a chord under its most likely name.
func (s *stretch) named() Heard {
	h := Heard{From: s.from(), To: timeOf(s.end), Chord: Chord{Root: s.chord % 12, Third: Major}}
	if s.chord >= 12 {
		h.Chord.Third = Minor
	}
	return h
}
