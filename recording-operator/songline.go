package main

// The chords that somebody hears, on the line that a chord loop has. They are of the first
// input of spec.chords.inputs that has any. Whoever can read a loop can read this: the lit
// block is the chord of now, the bright one after it comes next, and everything else is dim.

import (
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

const (
	// pastOnLine is how many chords the line has before the one of now, which so never
	// changes its place.
	pastOnLine = 2

	// songRests is how long the line stays when nothing sounds. Chords with a longer
	// rest between them belong to two songs.
	songRests = 4 * time.Second

	// chordStays is how long a name stays in the lit block when nobody is sure any more. Near
	// each change of a song that people hear at once, that is so for up to a
	// second. A name that comes back within that time was there all along.
	chordStays = 1300 * time.Millisecond
)

// isHeard reports whether the input sounds, or did a moment ago.
func (c songChords) isHeard(now time.Time) bool {
	return !c.soundedAt.IsZero() && now.Sub(c.soundedAt) < songRests
}

// comes reports whether a song is about to sound. With the splitter, its first chord is
// known some seconds before anybody hears it, so that somebody can come in with it.
func (c songChords) comes(now time.Time) bool {
	return c.next != "" && c.at.After(now)
}

// drawPlayedSong returns nil when there is nothing to show.
func (p *pages) drawPlayedSong(f facts) *picturedLoop {
	for _, heard := range f.chords {
		drawn := heard.line(f)
		if drawn == nil {
			// Something without a name, such as a voice, leaves the line to the next input.
			continue
		}
		if !p.clockGoes(f) {
			drawn.Name = heard.input
		}
		return drawn
	}
	return nil
}

func (c songChords) line(f facts) *picturedLoop {
	if !c.isHeard(f.now) && !c.comes(f.now) {
		return nil
	}
	if c.form != nil {
		if drawn := c.form.draw(f, c.next); drawn != nil {
			return drawn
		}
	}
	return c.draw(f)
}

// played returns the sure chords with the one of now at the end, oldest first. Two stretches
// of one chord with little time between them are one.
func (c songChords) played(now time.Time) []pastChord {
	heard := slices.Clone(c.past)
	if c.now != "" && !c.from.IsZero() {
		heard = append(heard, pastChord{c.now, c.from, now})
	}
	var played []pastChord
	for _, each := range heard {
		if last := len(played) - 1; last >= 0 && each.from.Sub(played[last].to) < chordStays && sameChord(played[last].name, each.name) {
			each.from = played[last].from
			played = played[:last]
		}
		played = append(played, each)
	}
	return played
}

// sameChord reports whether two names can be one chord. The third of a chord is often known
// after its root, or not any more when the strings fade, and A5 is Am or A then.
func sameChord(one, other string) bool {
	if one == other {
		return true
	}
	first, err := chord.Read(one)
	if err != nil {
		return false
	}
	second, err := chord.Read(other)
	if err != nil || first.Root != second.Root || first.Bass != second.Bass {
		return false
	}
	open := func(c chord.Chord) bool { return c.Third == 0 && c.Fifth == 7 && c.Seventh == 0 }
	return open(first) || open(second)
}

// draw puts the last chords and the next one on places that stay the same. The last one is
// in the lit block while somebody hears it, and stays in its place without the light until
// there is another name. So the line never moves without a new chord.
func (c songChords) draw(f facts) *picturedLoop {
	drawn := &picturedLoop{Bars: make([][]string, pastOnLine+2), Heard: true}
	for index := range drawn.Bars {
		drawn.Bars[index] = []string{}
	}
	played, since := c.played(f.now), f.now
	place, last := pastOnLine, ""
	for _, each := range slices.Backward(played) {
		if place < 0 || since.Sub(each.to) >= songRests {
			break
		}
		drawn.Bars[place] = []string{each.name}
		if place == pastOnLine {
			last = each.name
		}
		since = each.from
		place--
	}
	if last != "" && f.now.Sub(played[len(played)-1].to) < chordStays {
		drawn.Now = &picturedChord{Bar: pastOnLine + 1, Chord: 1}
	}
	// The next chord can be the one whose name went away. It goes on then.
	if c.next != "" && (c.next != last || drawn.Now == nil) {
		drawn.Bars[pastOnLine+1] = []string{c.next}
		drawn.Next = &picturedChord{Bar: pastOnLine + 2, Chord: 1}
		if drawn.Now != nil {
			// A chord that is late can have a time before the one of now, and is due.
			from := played[len(played)-1].from
			until := c.at
			if earliest := from.Add(lineStep); until.Before(earliest) {
				until = earliest
			}
			drawn.lasts(f, from, until)
		}
	}
	if last == "" && drawn.Next == nil {
		return nil
	}
	return drawn
}

// draw shows all of the form with the place in it, as a loop. It returns nil when the time
// isn't in this pass of the form or the next one.
func (s songForm) draw(f facts, next string) *picturedLoop {
	bars := len(s.halves) / 2
	over := f.now.Sub(s.began)
	if over < 0 || over >= 2*time.Duration(bars)*s.bar {
		return nil
	}
	count := int(over / s.bar)
	at := count % bars
	texts := make([]string, bars)
	for index := range texts {
		texts[index] = s.textOf(index)
	}
	drawn := &picturedLoop{Bars: barsOfLoop(texts), Now: &picturedChord{Bar: at + 1, Chord: 1}}
	begins := s.began.Add(time.Duration(count) * s.bar)
	if len(drawn.Bars[at]) == 2 && float64(f.now.Sub(begins)) >= s.middle*float64(s.bar) {
		drawn.Now.Chord = 2
	}
	if after := nextChord(drawn.Bars, *drawn.Now); after != nil && drawn.Bars[after.Bar-1][after.Chord-1] == next {
		drawn.Next = after
	}
	drawn.lasts(f, begins, begins.Add(s.bar))
	return drawn
}

// textOf returns a bar as a loop has it. A chord that begins in the middle needs the one
// before it.
func (s songForm) textOf(bar int) string {
	first, second := s.halves[2*bar], s.halves[2*bar+1]
	for back := 1; first == "" && second != "" && back < len(s.halves); back++ {
		first = s.halves[(2*bar+len(s.halves)-back)%len(s.halves)]
	}
	if first == second {
		second = ""
	}
	return strings.TrimSpace(first + " " + second)
}
