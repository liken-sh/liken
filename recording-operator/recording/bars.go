package recording

import "math"

// leadInSeconds is how long somebody has before a take in a song without a
// tempo.
const leadInSeconds = 4

// Bars are the bar lines of a song, as frames of the song. Line 0 is frame 0.
type Bars struct {
	beats int
	// beat is the length of a beat in frames, with its fraction.
	beat float64
	// close is how far a place can be from a line and still be on it.
	close float64
}

// Bars returns the bar lines of a song, and false when it has none. The lines
// follow the click, also when the layers were played to another tempo. A song
// without a grid has lines only until its first layer decides whether it gets
// one.
func (s *Song) Bars() (Bars, bool) {
	if s.Spec.Click == nil || s.Spec.Grid == nil && len(s.Spec.KeptLayers()) > 0 {
		return Bars{}, false
	}
	return s.clickBars()
}

func (s *Song) clickBars() (Bars, bool) {
	click := s.Spec.Click
	if click == nil || click.BeatsPerMinute <= 0 || click.Beats < 1 {
		return Bars{}, false
	}
	rate := float64(s.Spec.SampleRate)
	return Bars{beats: click.Beats, beat: rate * 60 / click.BeatsPerMinute, close: rate / 50}, true
}

// Beat returns the frame of a beat, where 0 is the first one of the song. The
// player rounds in the same way, so a line is where the click sounds.
func (b Bars) Beat(number int64) int64 {
	return int64(math.RoundToEven(float64(number) * b.beat))
}

// Line returns the frame of a bar line.
func (b Bars) Line(number int64) int64 { return b.Beat(number * int64(b.beats)) }

func (b Bars) bar() float64 { return float64(b.beats) * b.beat }

// Nearest returns the number of the line that is closest to a place, and
// whether the place is on it.
func (b Bars) Nearest(place int64) (number int64, on bool) {
	number = int64(math.Round(float64(place) / b.bar()))
	return number, math.Abs(float64(place-b.Line(number))) < b.close
}

// Before returns the last line before a place, and After the first one after
// it. A place on a line is neither before nor after that line.
func (b Bars) Before(place int64) int64 {
	number, on := b.Nearest(place)
	if on || b.Line(number) > place {
		return number - 1
	}
	return number
}

func (b Bars) After(place int64) int64 {
	number, on := b.Nearest(place)
	if on || b.Line(number) < place {
		return number + 1
	}
	return number
}

// CountIn returns where a take from this place begins to run, and a frame on
// which a bar begins. The count-in always starts with a beat 1. So from the
// middle of a bar, it starts at the bar line before and is longer. When the
// place isn't on a beat, because the song has no grid or its tempo changed,
// beat 1 is at the place.
func (s *Song) CountIn(place int64) (from, beatOne int64) {
	click, tempo := s.clickBars()
	if !tempo {
		return place - leadInSeconds*s.Spec.SampleRate, place
	}
	beatOne = place
	if bars, has := s.Bars(); has {
		if beat := bars.Beat(int64(math.Round(float64(place) / bars.beat))); math.Abs(float64(beat-place)) < bars.close {
			beatOne = 0
		}
	}
	count := int64(s.Spec.Click.CountInBars)
	if count == 0 {
		return place, beatOne
	}
	if beatOne == place {
		return place - click.Line(count), beatOne
	}
	number, on := click.Nearest(place)
	if !on {
		number = click.Before(place)
	}
	return click.Line(number - count), beatOne
}
