package main

// The keys that move through a song, and its flags.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// jumpLate is how much later than the music somebody presses a key.
	jumpLate = 300 * time.Millisecond

	// flagsApart is in seconds. Two flags are never closer, and a flag that close
	// to the start is at the start.
	flagsApart = .8
)

// flagNames are the names that the key n gives, one after the other.
var flagNames = []string{"verse", "chorus", "bridge", "solo", "outro"}

// songStop is a place that the arrows go to, in frames.
type songStop struct {
	at    int64
	label string
	end   bool
}

// stopsOf returns the start, the flags, and the end of a song. A flag at the
// start has the place of the start, and one after the end isn't there.
func stopsOf(song *recording.Song) []songStop {
	rate, length := song.Spec.SampleRate, song.Length()
	var stops []songStop
	for _, flag := range song.Spec.Flags {
		if length == 0 || flag.At < length-rate/2 {
			stops = append(stops, songStop{at: flag.At, label: flagLabel(flag)})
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

func flagLabel(flag recording.Flag) string {
	if flag.Name != "" {
		return flag.Name
	}
	return flag.Letter
}

// flagAt returns the flag at a place, or nil.
func flagAt(song *recording.Song, place int64) *recording.Flag {
	at := slices.IndexFunc(song.Spec.Flags, func(f recording.Flag) bool { return near(f.At, place, song.Spec.SampleRate/10) })
	if at < 0 {
		return nil
	}
	return &song.Spec.Flags[at]
}

func near(a, b, apart int64) bool { return max(a-b, b-a) < apart }

// placeActions moves the place, and puts a flag there.
func (p *pages) placeActions(actions map[string]action) {
	s := p.song
	song := s.view()
	length := song.Length()
	if length > 0 {
		actions["left"], actions["right"] = p.move(song, -1), p.move(song, 1)
		if s.run != nil || s.place < length-song.Spec.SampleRate/10 || flagAt(song, s.place) != nil {
			actions["f"] = func(f facts, _ keyPress) { p.flag(f, song) }
		}
	}
	if s.run != nil || s.place > 0 {
		actions["home"] = func(f facts, _ keyPress) { p.goTo(f, 0) }
	}
	if here := flagAt(song, s.place); here != nil && s.run == nil {
		actions["n"] = func(f facts, _ keyPress) {
			next := ""
			if at := slices.Index(flagNames, here.Name); at+1 < len(flagNames) {
				next = flagNames[at+1]
			}
			letter := here.Letter
			s.edit(f, func(spec *recording.SongSpec) {
				if at := slices.IndexFunc(spec.Flags, func(f recording.Flag) bool { return f.Letter == letter }); at >= 0 {
					spec.Flags[at].Name = next
				}
			})
		}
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
// the next flag. While the song plays, it goes on from there.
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
		// A second time goes to the flag before this one.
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

// flag puts a flag at the place, on the nearest bar line, or takes away the one
// that is there. While the song plays, somebody presses the key a little late.
func (p *pages) flag(f facts, song *recording.Song) {
	s := p.song
	rate, length := song.Spec.SampleRate, song.Length()
	bars, has := song.Bars()
	if here := flagAt(song, s.place); here != nil && s.run == nil {
		letter := here.Letter
		s.letters = max(s.letters, highestLetter(song))
		s.edit(f, func(spec *recording.SongSpec) {
			spec.Flags = slices.DeleteFunc(spec.Flags, func(f recording.Flag) bool { return f.Letter == letter })
		})
		return
	}
	at, apart, step := s.place, int64(flagsApart*float64(rate)), rate/10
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
	if held := slices.IndexFunc(song.Spec.Flags, func(f recording.Flag) bool { return near(f.At, at, apart) }); held >= 0 {
		s.place = song.Spec.Flags[held].At
		return
	}
	s.place = at
	s.letters = max(s.letters, highestLetter(song)) + 1
	added := recording.Flag{Letter: flagLetter(s.letters), At: at}
	s.edit(f, func(spec *recording.SongSpec) {
		if !slices.ContainsFunc(spec.Flags, func(f recording.Flag) bool { return f.Letter == added.Letter }) {
			spec.Flags = append(spec.Flags, added)
		}
	})
}

// flagLetter returns A to Z, and AA after that.
func flagLetter(number int) string {
	letter := string(rune('A' + (number-1)%26))
	if number > 26 {
		return flagLetter((number-1)/26) + letter
	}
	return letter
}

func highestLetter(song *recording.Song) int {
	highest := 0
	for _, flag := range song.Spec.Flags {
		number := 0
		for _, letter := range flag.Letter {
			number = number*26 + int(letter-'A') + 1
		}
		highest = max(highest, number)
	}
	return highest
}
