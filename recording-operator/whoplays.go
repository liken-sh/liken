package main

// Which input somebody played. Nothing but the levels of the tracks can say it,
// because the tuner has no answer for drums and synthesizers.
//
// The rule:
//
//  1. An input was played when it got at least 12 dB louder than it is in a quiet
//     room.
//  2. Of those, the one that rose most is the take: how far it rose, added up
//     over the whole attempt. It is compared with what it had while the song
//     played and nobody recorded, because a microphone also hears the loudspeakers.
//  3. An input that has the notes of an earlier layer hears the loudspeakers. It
//     loses against any other one.
//
// The key i repairs a wrong answer, so a doubt never loses a take.

import (
	"cmp"
	"math"
	"slices"
	"time"
)

const (
	// playedRise is how many decibels an input has to rise.
	playedRise = 12.0

	// The level of a quiet input is between these two. A lower one is digital
	// silence, and with a higher one somebody played all the time.
	quietest, loudestQuiet = -75.0, -50.0
	unknownQuiet           = -60.0

	// surelyPlayed is in dBFS. Between takes, the page names an input from there
	// on.
	surelyPlayed = -40.0

	// An input beside the first one counts when it sounded this long, and isn't
	// this much quieter. A microphone hears its neighbor more quietly.
	alsoPlayed  = 500 * time.Millisecond
	alsoQuieter = 15.0

	// echoNotes is how many pitches it takes to call an input an echo, and
	// echoShare is how many of them have to be the ones of a layer.
	echoNotes = 10
	echoShare = 0.7

	// quietSeconds is how many seconds of each kind the ears remember.
	quietSeconds = 60
)

// heardLevel is the highest level of a track since the line before, in dBFS.
type heardLevel struct {
	name string
	peak float64
}

// ears know how loud each track is while nobody plays.
type ears struct {
	// room is for a room in which the layers are silent too, and song for one
	// in which they play.
	room, song map[string]*lastSeconds
}

// lastSeconds has the highest level of each of the last seconds.
type lastSeconds struct {
	tops  []float64
	since time.Time
}

func (s *lastSeconds) add(now time.Time, peak float64) {
	if len(s.tops) == 0 || now.Sub(s.since) >= time.Second {
		s.tops, s.since = append(s.tops, peak), now
		s.tops = s.tops[max(0, len(s.tops)-quietSeconds):]
		return
	}
	s.tops[len(s.tops)-1] = max(s.tops[len(s.tops)-1], peak)
}

func (e *ears) hear(now time.Time, levels []heardLevel, songPlays bool) {
	if e.room == nil {
		e.room, e.song = map[string]*lastSeconds{}, map[string]*lastSeconds{}
	}
	kept := e.room
	if songPlays {
		kept = e.song
	}
	for _, level := range levels {
		if kept[level.name] == nil {
			kept[level.name] = &lastSeconds{}
		}
		kept[level.name].add(now, level.peak)
	}
}

// quiet returns the level of a track in a quiet room: its quietest second. So
// somebody who practises between the takes doesn't raise it.
func (e *ears) quiet(track string) float64 {
	held := e.room[track]
	if held == nil {
		return unknownQuiet
	}
	return min(loudestQuiet, max(quietest, slices.Min(held.tops)))
}

// beside returns the usual level of a track while the song plays, and never less
// than in a quiet room.
func (e *ears) beside(track string) float64 {
	quiet := e.quiet(track)
	held := e.song[track]
	if held == nil {
		return quiet
	}
	tops := slices.Sorted(slices.Values(held.tops))
	return max(quiet, tops[len(tops)/2])
}

// rises reports whether somebody plays on a track.
func (e *ears) rises(level heardLevel) bool { return level.peak >= e.quiet(level.name)+playedRise }

// tally adds up what each track had during an attempt.
type tally map[string]*trackTally

type trackTally struct {
	// rose is in decibels times seconds, over the level beside the song, and
	// roseInRoom over the one of a quiet room.
	rose, roseInRoom float64
	// up is how long somebody played.
	up  time.Duration
	top float64
	// notes counts the pitches, and echoes the ones that an earlier layer has at
	// the same place.
	notes, echoes int
	// last is the last place in the song at which the track wasn't quiet.
	last int64
}

func (t tally) of(track string) *trackTally {
	if t[track] == nil {
		t[track] = &trackTally{top: math.Inf(-1), last: math.MinInt64}
	}
	return t[track]
}

// hear adds a line of levels, which stands for a time, at a place in the song.
func (t tally) hear(e *ears, levels []heardLevel, lasted time.Duration, place int64) {
	for _, level := range levels {
		held := t.of(level.name)
		quiet, beside := e.quiet(level.name), e.beside(level.name)
		held.top = max(held.top, level.peak)
		if level.peak >= quiet+playedRise/2 {
			held.last = max(held.last, place)
		}
		if level.peak < quiet+playedRise {
			continue
		}
		held.up += lasted
		held.roseInRoom += (level.peak - quiet) * lasted.Seconds()
		if level.peak >= beside+playedRise {
			held.rose += (level.peak - beside) * lasted.Seconds()
		}
	}
}

// hearNote adds a pitch in hertz. layers has the pitches of the layers that play
// at the same place.
func (t tally) hearNote(track string, hertz float64, layers []float64) {
	held := t.of(track)
	held.notes++
	if slices.ContainsFunc(layers, func(other float64) bool { return isSameNote(hertz, other) }) {
		held.echoes++
	}
}

// isSameNote ignores the octave, because the pitch of a chord or of a
// loudspeaker can be found in another one.
func isSameNote(a, b float64) bool {
	if a <= 0 || b <= 0 {
		return false
	}
	octaves := math.Log2(a / b)
	return math.Abs(octaves-math.Round(octaves))*1200 <= sameNote
}

// whoPlayed returns the names of the rows that somebody played, the one that
// rose most first. The list is empty when nobody did.
func whoPlayed(rows []inputRow, heard tally) []string {
	type score struct {
		name             string
		rose, roseInRoom float64
		up               time.Duration
		top              float64
		echo             bool
	}
	var scores []score
	for _, row := range rows {
		each := score{name: row.name, top: math.Inf(-1)}
		notes, echoes := 0, 0
		for _, track := range row.tracks {
			held := heard[track.name]
			if held == nil {
				continue
			}
			each.rose, each.roseInRoom = max(each.rose, held.rose), max(each.roseInRoom, held.roseInRoom)
			each.up, each.top = max(each.up, held.up), max(each.top, held.top)
			notes, echoes = notes+held.notes, echoes+held.echoes
		}
		each.echo = notes >= echoNotes && float64(echoes) >= echoShare*float64(notes)
		if !row.backing && each.up > 0 {
			scores = append(scores, each)
		}
	}
	if slices.ContainsFunc(scores, func(s score) bool { return !s.echo }) {
		// Somebody can also play an earlier layer again, note for note.
		scores = slices.DeleteFunc(scores, func(s score) bool { return s.echo })
	}
	slices.SortStableFunc(scores, func(a, b score) int {
		return cmp.Or(cmp.Compare(b.rose, a.rose), cmp.Compare(b.roseInRoom, a.roseInRoom))
	})
	var names []string
	for index, each := range scores {
		if index == 0 || each.up >= alsoPlayed && each.top >= scores[0].top-alsoQuieter {
			names = append(names, each.name)
		}
	}
	return names
}

// leadIn is what the inputs had before the place of a take. Somebody who begins
// early played part of the take there.
type leadIn struct {
	places []int64
	// up has the tracks that somebody played at each of the places.
	up []map[string]bool
}

const (
	// heldInLeadIn is how long an input has to sound in a lead-in. The click from
	// a loudspeaker is shorter.
	heldInLeadIn = 300 * time.Millisecond

	// longestPickup is how long before a flag somebody can begin. A longer sound
	// is from somebody who plays along to what is there.
	longestPickup = 1400 * time.Millisecond

	// beforeLevel is how long before its level a sound can have begun.
	beforeLevel = 100 * time.Millisecond
)

func (l *leadIn) hear(e *ears, levels []heardLevel, place int64) {
	up := map[string]bool{}
	for _, level := range levels {
		if e.rises(level) {
			up[level.name] = true
		}
	}
	l.places, l.up = append(l.places, place), append(l.up, up)
}

// began returns the place at which somebody began to play one of the tracks,
// and false when nobody did before the end of the lead-in. whole asks for the
// first sound that lasts. Otherwise, only one that goes on into the take counts,
// because a flag has music before it. The decay of what somebody played earlier
// is no beginning.
func (l *leadIn) began(tracks []string, end, rate int64, whole bool) (int64, bool) {
	frames := func(d time.Duration) int64 { return framesIn(d, rate) }
	begin, silent := int64(0), false
	sounds := false
	for index, place := range l.places {
		up := slices.ContainsFunc(tracks, func(name string) bool { return l.up[index][name] })
		switch {
		case !up:
			if sounds && whole && place-begin >= frames(heldInLeadIn) {
				return begin - frames(beforeLevel), true
			}
			sounds, silent = false, true
		case !sounds && silent:
			begin, sounds = place, true
		}
	}
	long := end - begin
	if !sounds || whole && long < frames(heldInLeadIn) || !whole && long >= frames(longestPickup) {
		return 0, false
	}
	return begin - frames(beforeLevel), true
}
