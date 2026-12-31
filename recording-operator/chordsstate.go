package main

// GET /state of the chord finder, a stream of JSON lines. A line comes at each change, and at
// least once a second. control reads it. It looks like this:
//
//	{"time":1798671600000000000,"inputs":[
//	 {"name":"phone","beat":500000000,
//	  "now":{"name":"Am","from":1798671598200000000,"sure":true},
//	  "next":{"name":"F","at":1798671600200000000,"sure":true},
//	  "heard":[{"name":"G","from":1798671596200000000,"to":1798671598200000000,"sure":true}],
//	  "form":{"beats":16,"meter":4,"began":1798671590200000000,"chords":[{"name":"Am","beat":0},{"name":"F","beat":4}]}},
//	 {"name":"guitar","beat":0}]}
//
// The inputs are always all there, in the order of spec.chords.inputs. Every time is in
// nanoseconds of the finder's own clock, and the moment at which somebody hears the sound. time
// is when the line was sent, so that a reader on another machine can translate the others.

import (
	"encoding/json"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordear"
)

type chordsLine struct {
	Time   int64           `json:"time,omitempty"`
	Inputs []chordsOfInput `json:"inputs"`
}

// chordsOfInput is what the finder knows of one input.
type chordsOfInput struct {
	Name string `json:"name"`
	// Beat is the length of a beat, and 0 while nobody knows it.
	Beat int64 `json:"beat"`
	// Now is absent while nothing sounds, and while nobody knows what a player hears. When Sure
	// is false, something sounds, and its name isn't known.
	Now  *chordNow  `json:"now,omitempty"`
	Next *chordNext `json:"next,omitempty"`
	// Heard has the chords before Now, the oldest first.
	Heard []chordHeard `json:"heard,omitempty"`
	// Form is there when the song repeats itself for sure.
	Form *chordForm `json:"form,omitempty"`
}

type chordNow struct {
	Name string `json:"name"`
	From int64  `json:"from"`
	Sure bool   `json:"sure"`
}

type chordNext struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
	Sure bool   `json:"sure"`
}

type chordHeard struct {
	Name string `json:"name"`
	From int64  `json:"from"`
	To   int64  `json:"to"`
	Sure bool   `json:"sure"`
}

type chordForm struct {
	Beats  int           `json:"beats"`
	Meter  int           `json:"meter"`
	Began  int64         `json:"began"`
	Chords []placedChord `json:"chords"`
}

type placedChord struct {
	Name string `json:"name"`
	Beat int    `json:"beat"`
}

// nextOverdue is how long the next chord can be late before nobody knows when it comes.
const nextOverdue = 500 * time.Millisecond

func (l chordsLine) withoutTime() []byte {
	l.Time = 0
	line, _ := json.Marshal(l)
	return line
}

// state returns the line for now, with the lock held.
func (p *chordsProgram) state(now time.Time) chordsLine {
	if !p.lostAt.IsZero() && !p.direct && now.Sub(p.lostAt) >= silentSplitter {
		p.later.lose(p.lostAt.Add(silentSplitter))
	}
	line := chordsLine{Time: now.UnixNano(), Inputs: []chordsOfInput{}}
	for _, input := range p.inputs {
		line.Inputs = append(line.Inputs, p.stateOf(input, now))
	}
	return line
}

func (p *chordsProgram) stateOf(input *listenedInput, now time.Time) chordsOfInput {
	stamp := func(at time.Time) int64 { return now.UnixNano() + int64(at.Sub(now).Round(time.Millisecond)) }
	line, later := chordsOfInput{Name: input.name}, p.laterOf(input)
	span, sent, hears := later.at(now)
	if hears {
		if song := input.sound.at(sent); song != nil {
			p.tell(&line, later, song, span, sent, stamp)
		}
		if now := line.Now; now != nil && p.starting && input.splits {
			// The delay is only about right, so this chord is still the next one.
			line.Now, line.Next = nil, &chordNext{now.Name, now.From, now.Sure}
		}
	} else if span, hears = later.soon(now); hears {
		sent = span.from
	}
	if hears && line.Now == nil && line.Next == nil {
		line.Next = input.sound.after(sent, span, &p.heard, stamp)
	}
	if next := line.Next; next != nil && next.At < stamp(now.Add(-nextOverdue)) {
		line.Next = nil // As when the splitter needs longer to start than it said.
	}
	return line
}

// tell writes what an ear knows about the place in a song that somebody hears now.
func (p *chordsProgram) tell(line *chordsOfInput, later *heardLater, song *heardSong, span heardSpan, sent time.Time, stamp func(time.Time) int64) {
	song.ear.At(song.place(sent), &p.heard)
	known := &p.heard
	line.Beat = known.Beat.Nanoseconds()
	if known.Sounds {
		from, _, ok := later.heard(song.sent(known.Now.From), sent.Add(time.Nanosecond))
		if !ok {
			from = sent.Add(span.delay)
		}
		line.Now = &chordNow{known.Now.Chord.Name(), stamp(from), known.Now.Sure}
	}
	if known.HasNext {
		line.Next = span.next(song, known.Next, stamp)
	}
	for _, each := range known.Past {
		if from, to, ok := later.heard(song.sent(each.From), song.sent(each.To)); ok {
			line.Heard = append(line.Heard, chordHeard{each.Chord.Name(), stamp(from), stamp(to), each.Sure})
		}
	}
	if known.HasForm {
		line.Form = &chordForm{Beats: known.Form.Beats, Meter: known.Form.Meter, Began: stamp(song.sent(known.Form.Began).Add(span.delay))}
		for _, each := range known.Form.Chords {
			line.Form.Chords = append(line.Form.Chords, placedChord{each.Chord.Name(), each.Beat})
		}
	}
}

// next returns nil for a chord that nobody will hear with this delay.
func (s heardSpan) next(song *heardSong, chord chordear.Heard, stamp func(time.Time) int64) *chordNext {
	sent := song.sent(chord.From)
	if !s.to.IsZero() && !sent.Before(s.to) {
		return nil
	}
	return &chordNext{chord.Chord.Name(), stamp(sent.Add(s.delay)), chord.Sure}
}

// at returns the song that sounded at a time, or nil in a silence.
func (p *inputSound) at(sent time.Time) *heardSong {
	for index := len(p.songs) - 1; index >= 0; index-- {
		song := p.songs[index]
		if song.sent(0).After(sent) {
			continue
		}
		if song.over && !sent.Before(song.sent(song.ear.Heard())) {
			return nil
		}
		return song
	}
	return nil
}

// place is where the song was at a time. The sound of the last moment is still on its way.
func (s *heardSong) place(sent time.Time) time.Duration {
	return min(max(sent.Sub(s.sent(0)), 0), s.ear.Heard())
}

// after returns the first chord that a player hears after a silence, when the finder has heard
// it already.
func (p *inputSound) after(sent time.Time, span heardSpan, known *chordear.State, stamp func(time.Time) int64) *chordNext {
	for _, song := range p.songs {
		if !song.over && song.ear.Heard() == 0 || song.over && !sent.Before(song.sent(song.ear.Heard())) {
			continue
		}
		song.ear.At(song.place(sent), known)
		switch {
		case known.Sounds && known.Now.Sure:
			first := known.Now
			first.From = max(first.From, song.place(sent))
			return span.next(song, first, stamp)
		case known.HasNext:
			return span.next(song, known.Next, stamp)
		}
	}
	return nil
}
