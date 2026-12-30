package main

// The keys that move through a song, and its sections.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// jumpLate is how much later than the music somebody presses a key.
	jumpLate = 300 * time.Millisecond

	// sectionsApart is in seconds. Two sections are never closer, and one that
	// close to the start is at the start.
	sectionsApart = .8
)

// sectionNames are the names that the key f gives, one after the other. The last
// step takes the name away.
var sectionNames = []string{"", "verse", "chorus", "bridge", "solo", "intro", "outro"}

// nextSectionName returns false for a name that somebody wrote with kubectl, which
// the key must not replace.
func nextSectionName(name string) (string, bool) {
	at := slices.Index(sectionNames, name)
	return sectionNames[(at+1)%len(sectionNames)], at >= 0
}

// songStop is a place that the arrows go to, in frames.
type songStop struct {
	at    int64
	label string
	end   bool
}

// stopsOf returns the start, the sections, and the end of a song. A section at the
// start has the place of the start, and one after the end isn't there.
func stopsOf(song *recording.Song) []songStop {
	rate, length := song.Spec.SampleRate, song.Length()
	var stops []songStop
	for _, section := range song.Spec.Places() {
		if length == 0 || section.At < length-rate/2 {
			stops = append(stops, songStop{at: section.At, label: sectionLabel(section)})
		}
	}
	slices.SortStableFunc(stops, func(a, b songStop) int { return int(a.at - b.at) })
	if length == 0 && len(stops) == 0 {
		return nil
	}
	if len(stops) == 0 || stops[0].at >= rate/10 {
		stops = append([]songStop{{label: "start"}}, stops...)
	}
	if length > 0 {
		stops = append(stops, songStop{at: length, label: playingTime(float64(length) / float64(rate)), end: true})
	}
	return stops
}

func sectionLabel(section recording.Section) string {
	if section.Name != "" {
		return section.Name
	}
	return section.Letter
}

// sectionAt returns the section at a place, or nil.
func sectionAt(song *recording.Song, place int64) *recording.Section {
	held := song.Spec.Places()
	at := slices.IndexFunc(held, func(s recording.Section) bool { return near(s.At, place, song.Spec.SampleRate/10) })
	if at < 0 {
		return nil
	}
	return &held[at]
}

func near(a, b, apart int64) bool { return max(a-b, b-a) < apart }

// sectionHere returns the section that the keys change, or nil. While somebody
// listens there is none, because the place moves on.
func (s *openedSong) sectionHere(song *recording.Song) *recording.Section {
	if s.run != nil {
		return nil
	}
	return sectionAt(song, s.place)
}

// placeActions moves the place, and puts a section there. On a section, the same key
// gives it the next name, and removes it with shift.
func (p *pages) placeActions(actions map[string]action) {
	s := p.song
	song := s.view()
	length := song.Length()
	if length > 0 {
		actions["left"], actions["right"] = p.move(song, -1), p.move(song, 1)
		here := s.sectionHere(song)
		if s.run != nil || s.place < length-song.Spec.SampleRate/10 || here != nil {
			actions["f"] = func(f facts, k keyPress) {
				switch {
				case here == nil && !k.shift:
					p.putSection(f, song)
				case here == nil:
				case k.shift:
					s.letters = max(s.letters, highestLetter(song))
					s.edit(f, removeSection(here.Letter))
				default:
					if next, known := nextSectionName(here.Name); known {
						s.edit(f, nameSection(here.Letter, next))
					}
				}
			}
		}
	}
	if s.run != nil || s.place > 0 {
		actions["home"] = func(f facts, _ keyPress) { p.goTo(f, 0) }
	}
}

func (p *pages) goTo(f facts, place int64) {
	if p.song.run != nil {
		p.jump(f, place)
		return
	}
	p.song.place = place
}

// move goes by a bar, or by a second in a song without bars, and with shift to
// the next section. While the song plays, it goes on from there.
func (p *pages) move(song *recording.Song, by int) action {
	s := p.song
	rate, length := song.Spec.SampleRate, song.Length()
	return func(f facts, k keyPress) {
		now, late := s.place, int64(0)
		if s.run != nil {
			now = max(0, s.position(f))
			late = framesIn(jumpLate, rate)
		}
		if k.shift {
			p.moveToStop(f, song, now, by)
			return
		}
		to := now + int64(by)*rate
		if bars, has := song.Bars(); has {
			late = min(late, (bars.Line(1)-bars.Line(0))/4)
			if by > 0 {
				to = bars.Line(bars.After(now))
			} else {
				to = bars.Line(bars.Before(now - late))
			}
		}
		if s.run != nil {
			length -= rate
		}
		p.goTo(f, max(0, min(length, to)))
	}
}

func (p *pages) moveToStop(f facts, song *recording.Song, now int64, by int) {
	rate, stops := song.Spec.SampleRate, stopsOf(song)
	before := now - rate/10
	if p.song.run != nil {
		// A second time goes to the section before this one.
		before = now - rate
	}
	at := slices.IndexFunc(stops, func(stop songStop) bool { return stop.at > now+rate/10 })
	if by < 0 {
		at = -1
		for index, stop := range stops {
			if stop.at < before {
				at = index
			}
		}
	}
	if at < 0 || p.song.run != nil && stops[at].end {
		return
	}
	p.goTo(f, stops[at].at)
}

// putSection puts a section at the place, on the nearest bar line. While the song
// plays, somebody presses the key a little late.
func (p *pages) putSection(f facts, song *recording.Song) {
	s := p.song
	rate, length := song.Spec.SampleRate, song.Length()
	bars, has := song.Bars()
	at, apart, step := s.place, int64(sectionsApart*float64(rate)), rate/10
	if has {
		step = bars.Line(1)
		apart = min(apart, step/2)
	}
	if s.run != nil {
		at = max(0, s.position(f)-min(framesIn(jumpLate, rate), step/4))
	}
	if has {
		number, _ := bars.Nearest(at)
		at = bars.Line(number)
	}
	if latest := length - rate*6/10; at > length-rate/2 {
		at = latest / step * step
	}
	if at < apart {
		at = 0
	}
	held := song.Spec.Places()
	if beside := slices.IndexFunc(held, func(s recording.Section) bool { return near(s.At, at, apart) }); beside >= 0 {
		s.place = held[beside].At
		return
	}
	s.place = at
	s.letters = max(s.letters, highestLetter(song)) + 1
	s.edit(f, addSection(recording.Section{Letter: sectionLetter(s.letters), At: at}))
}

// sectionLetter returns A to Z, and AA after that.
func sectionLetter(number int) string {
	letter := string(rune('A' + (number-1)%26))
	if number > 26 {
		return sectionLetter((number-1)/26) + letter
	}
	return letter
}

func highestLetter(song *recording.Song) int {
	highest := 0
	for _, section := range song.Spec.Places() {
		number := 0
		for _, letter := range section.Letter {
			number = number*26 + int(letter-'A') + 1
		}
		highest = max(highest, number)
	}
	return highest
}
