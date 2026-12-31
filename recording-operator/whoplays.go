package main

// Which input somebody played. Nothing but the levels of the tracks can say it,
// because the tuner has no answer for drums and chords.
//
// The rule:
//
//  1. An input was played when it got at least 12 dB louder than it is in a quiet
//     room.
//  2. Of those, the one that rose most is the take: how far it rose, added up
//     over the whole attempt. It is compared with what it had while the song
//     played and nobody recorded, because a microphone also hears the loudspeakers.
//  3. Somebody who sings and plays at once is in the take with both. An input that
//     was nearly as loud as the first one for some seconds belongs to it.
//  4. An input that has the notes of an earlier layer hears the loudspeakers. It
//     loses against any other one. One whose sound was certainly a Sequencer's all the
//     time (sequencersound.go) loses against one that somebody played for some
//     seconds. A noise is shorter.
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

	// An input belongs to the take with the first one when it isn't this many
	// decibels quieter, for this many seconds or for a fifth of a shorter take. The
	// first one is measured by its usual loud second, which four of five aren't
	// above. In real sessions, a voice beside a guitar was at most 12 dB quieter, and
	// the guitar alone at least 15 dB quieter in the vocal microphone.
	besideQuieter = 12.0
	besideSeconds = 8

	// Any other input is named as one that also sounded when it did so for this
	// long, and isn't this much quieter.
	alsoPlayed  = 500 * time.Millisecond
	alsoQuieter = 15.0

	// echoNotes is how many pitches it takes to call an input an echo, and
	// echoShare is how many of them have to be the ones of a layer.
	echoNotes = 10
	echoShare = 0.7

	// sameNote is how many cents the same note can differ between two
	// microphones.
	sameNote = 60.0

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
	// up is how long somebody played, and programUp how much of that a Sequencer did.
	up, programUp time.Duration
	top           float64
	// notes counts the pitches, and echoes the ones that an earlier layer has at
	// the same place.
	notes, echoes int
	// seconds has what each second of the attempt had, and filled is how much time
	// is in them.
	seconds []heardSecond
	filled  time.Duration
	// last is the last place in the song at which the track wasn't quiet.
	last int64
}

// heardSecond is the highest level in one second. up means that somebody played,
// and rose that it was also louder than what the input has beside the song.
type heardSecond struct {
	top      float64
	up, rose bool
}

// add takes the level of a line that stands for a time.
func (t *trackTally) add(peak float64, up, rose bool, lasted time.Duration) {
	at := int(t.filled / time.Second)
	for len(t.seconds) <= at {
		t.seconds = append(t.seconds, heardSecond{top: math.Inf(-1)})
	}
	held := &t.seconds[at]
	held.top, held.up, held.rose = max(held.top, peak), held.up || up, held.rose || rose
	t.filled += lasted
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
		held.add(level.peak, level.peak >= quiet+playedRise, level.peak >= max(quiet, beside)+playedRise, lasted)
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

// whoPlayed returns the names of the rows that belong to the take, the one that
// rose most first, and the ones that only sounded beside it. Both are empty when
// nobody played.
func whoPlayed(rows []inputRow, heard tally) (take, also []string) {
	type score struct {
		name             string
		rose, roseInRoom float64
		up               time.Duration
		top              float64
		echo, program    bool
		seconds          []heardSecond
	}
	var scores []score
	for _, row := range rows {
		each := score{name: row.name, top: math.Inf(-1)}
		notes, echoes := 0, 0
		var up, programUp time.Duration
		for _, track := range row.tracks {
			held := heard[track.name]
			if held == nil {
				continue
			}
			each.rose, each.roseInRoom = max(each.rose, held.rose), max(each.roseInRoom, held.roseInRoom)
			each.up, each.top = max(each.up, held.up), max(each.top, held.top)
			each.seconds = louder(each.seconds, held.seconds)
			notes, echoes = notes+held.notes, echoes+held.echoes
			up, programUp = up+held.up, programUp+held.programUp
		}
		each.echo = notes >= echoNotes && float64(echoes) >= echoShare*float64(notes)
		each.program = programUp >= up
		if !row.backing && each.up > 0 {
			scores = append(scores, each)
		}
	}
	if slices.ContainsFunc(scores, func(s score) bool { return !s.program && s.up >= alsoPlayed }) {
		scores = slices.DeleteFunc(scores, func(s score) bool { return s.program })
	}
	if slices.ContainsFunc(scores, func(s score) bool { return !s.echo }) {
		// Somebody can also play an earlier layer again, note for note.
		scores = slices.DeleteFunc(scores, func(s score) bool { return s.echo })
	}
	if len(scores) == 0 {
		return nil, nil
	}
	slices.SortStableFunc(scores, func(a, b score) int {
		return cmp.Or(cmp.Compare(b.rose, a.rose), cmp.Compare(b.roseInRoom, a.roseInRoom))
	})
	var sounded []heardSecond
	for _, each := range scores {
		sounded = louder(sounded, each.seconds)
	}
	first := scores[0]
	take = []string{first.name}
	usual, long := usualTop(first.seconds, sounded)
	for _, each := range scores[1:] {
		switch {
		case playedBeside(first.seconds, each.seconds, usual, long):
			take = append(take, each.name)
		case each.up >= alsoPlayed && each.top >= first.top-alsoQuieter:
			also = append(also, each.name)
		}
	}
	return take, also
}

// usualTop returns the usual loud second of the first input, and in how many seconds
// anybody played, which sounded says.
func usualTop(first, sounded []heardSecond) (usual float64, long int) {
	tops := make([]float64, 0, len(sounded))
	for at, second := range sounded {
		if second.up {
			tops = append(tops, first[at].top)
		}
	}
	if len(tops) == 0 {
		return 0, 0
	}
	slices.Sort(tops)
	return tops[(len(tops)-1)*4/5], len(tops)
}

// playedBeside reports whether an input was nearly as loud as the first one for
// long enough. usual and long are from usualTop. A microphone that only hears its
// neighbor never gets that near, except when the neighbor has one loud moment, so
// each second is also compared with the same one of the first.
func playedBeside(first, other []heardSecond, usual float64, long int) bool {
	if long == 0 {
		return false
	}
	near, enough := 0, min(besideSeconds, max(1, (long+4)/5))
	for at, second := range other {
		if second.rose && second.top > max(usual, first[at].top)-besideQuieter {
			if near++; near >= enough {
				return true
			}
		}
	}
	return false
}

// louder joins the seconds of two inputs. Every track gets each line, so they
// have the same seconds. The caller must not change the result, because it can be b.
func louder(a, b []heardSecond) []heardSecond {
	if len(a) == 0 {
		return b
	}
	joined := slices.Clone(b)
	for at := range min(len(a), len(b)) {
		joined[at] = heardSecond{top: max(a[at].top, b[at].top), up: a[at].up || b[at].up, rose: a[at].rose || b[at].rose}
	}
	return joined
}

// whoCache has the last answer of whoPlayed for an attempt. A page asks for it several
// times with each line of levels, and an answer takes longer with each second of a take.
type whoCache struct {
	// lines counts what the tallies of the attempt got, and answered is that number
	// when the answer was found.
	lines, answered int
	inside          bool
	rows            []inputRow
	take, also      []string
}

// who is whoPlayed for one of the two tallies of the attempt.
func (r *run) who(rows []inputRow, inside bool) (take, also []string) {
	w := &r.whoHeard
	if w.rows == nil || w.answered != w.lines || w.inside != inside || !slices.EqualFunc(w.rows, rows, inputRow.isHeardAs) {
		w.answered, w.inside, w.rows = w.lines, inside, slices.Clone(rows)
		w.take, w.also = whoPlayed(rows, r.tallyOf(inside))
	}
	return slices.Clone(w.take), slices.Clone(w.also)
}

// isHeardAs reports whether whoPlayed sees no difference between two rows.
func (r inputRow) isHeardAs(other inputRow) bool {
	return r.name == other.name && r.backing == other.backing &&
		slices.EqualFunc(r.tracks, other.tracks, func(a, b inputTrack) bool { return a.name == b.name })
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

	// longestPickup is how long before a section somebody can begin. A longer sound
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
// because a section has music before it. The decay of what somebody played earlier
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
