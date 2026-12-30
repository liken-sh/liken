package main

// The keys of the click: its tempo, its beats, and the count-in.

import (
	"cmp"
	"math"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// slowestTempo and fastestTempo are the limits of the CRDs, in beats of the
	// meter. Where a beat is a quarter note, the keys go to fastestQuarters.
	slowestTempo, fastestTempo = 40, 480
	fastestQuarters            = 240

	// tapsApart is the longest time between two taps of a tempo, and tapsCount
	// how many of them count.
	tapsApart = 2 * time.Second
	tapsCount = 9
)

func (p *pages) pressClick(f facts, _ keyPress) {
	s := p.song
	click := s.view().Spec.Click
	if click == nil {
		s.lit, p.note = litClick, "no tempo yet: tap B"
		return
	}
	muted := !click.Muted
	s.edit(f, setClick(func(c *recording.Click) { c.Muted = muted }))
}

func setClick(set func(*recording.Click)) songEdit {
	return func(spec *recording.SongSpec) {
		if spec.Click != nil {
			set(spec.Click)
		}
	}
}

func (p *pages) tempoActions(actions map[string]action) {
	s := p.song
	song := s.view()
	click := song.Spec.Click
	step := func(by float64) action {
		return func(f facts, k keyPress) {
			switch {
			case click == nil:
				p.setTempo(f, 0)
			case k.shift:
				p.setTempo(f, click.BeatsPerMinute+10*by)
			default:
				p.setTempo(f, click.BeatsPerMinute+by)
			}
		}
	}
	actions["-"], actions["="], actions["b"] = step(-1), step(1), p.tap
	if click == nil {
		return
	}
	actions["r"] = func(f facts, _ keyPress) {
		beats, unit := nextMeter(click.Beats)
		s.edit(f, setClick(func(c *recording.Click) { c.Beats, c.Unit = beats, unit }))
	}
	actions["k"] = func(f facts, _ keyPress) {
		bars := (click.CountInBars + 1) % 3
		s.edit(f, setClick(func(c *recording.Click) { c.CountInBars = bars }))
		if s.lit != litClick {
			p.note = "count-in: " + barsWords(bars)
		}
	}
	if grid := song.Spec.PlayedTo(); grid != nil && grid.BeatsPerMinute != click.BeatsPerMinute {
		actions["g"] = func(f facts, _ keyPress) {
			s.edit(f, setClick(func(c *recording.Click) { c.BeatsPerMinute = grid.BeatsPerMinute }))
		}
	}
}

// tempoOfKeys returns the tempo that a key sets in place of the present one. A
// faster one than the keys go, such as from kubectl or from another meter, stays
// where it is, so that no key makes it jump.
func tempoOfKeys(asked, now float64, unit int) float64 {
	fastest := fastestQuarters
	if unit >= 8 {
		fastest = fastestTempo
	}
	return min(max(math.Round(asked), slowestTempo), max(float64(fastest), now))
}

func nextMeter(beats int) (int, int) {
	switch beats {
	case 4:
		return 3, 4
	case 3:
		return 6, 8
	case 6:
		return 2, 4
	}
	return 4, 4
}

func barsWords(bars int) string { return []string{"off", "1 bar", "2 bars"}[min(max(bars, 0), 2)] }

// setTempo sets the tempo, or with 0 the one of the last song. The first click
// of a song is heard, because somebody who sets a tempo wants to hear it.
func (p *pages) setTempo(f facts, beatsPerMinute float64) {
	first := *freshSong(f, "").Spec.Click
	if beatsPerMinute > 0 {
		now := cmp.Or(p.song.view().Spec.Click, &first)
		beatsPerMinute = tempoOfKeys(beatsPerMinute, now.BeatsPerMinute, now.Unit)
		first.BeatsPerMinute = beatsPerMinute
	}
	p.song.edit(f, func(spec *recording.SongSpec) {
		if spec.Click == nil {
			spec.Click = new(first)
		} else if beatsPerMinute > 0 {
			spec.Click.BeatsPerMinute = beatsPerMinute
		}
	})
}

// tap sets the tempo from the time between the taps.
func (p *pages) tap(f facts, k keyPress) {
	s := p.song
	s.lit = litClick
	at := k.when(f.now)
	if last := len(s.taps) - 1; last >= 0 && at.Before(s.taps[last]) {
		// Somebody else tapped on the keyboard since the hit.
		return
	}
	if !s.tapping(at) {
		s.taps = nil
	}
	s.taps = append(s.taps, at)
	s.taps = s.taps[max(0, len(s.taps)-tapsCount):]
	if beats := len(s.taps) - 1; beats > 0 {
		p.setTempo(f, float64(beats)*60/at.Sub(s.taps[0]).Seconds())
	}
}

// tapping reports whether another tap would count.
func (s *openedSong) tapping(now time.Time) bool {
	return len(s.taps) > 0 && now.Sub(s.taps[len(s.taps)-1]) <= tapsApart
}
