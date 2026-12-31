package main

// The chord loop of the clock on the live view. People type it (loopfield.go) or teach
// it (loopteach.go), and both write spec.clock.loop and nothing else.

import (
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// longestLoop is the limit of spec.clock.loop.bars in the CRD.
	longestLoop = 32

	// usualLoop is how many bars somebody teaches when there is no loop yet.
	usualLoop = 4
)

// loopNow returns the loop that the Recorder has, or an empty one.
func (c clockFacts) loopNow() recording.Loop {
	if c.wanted == nil || c.wanted.Loop == nil {
		return recording.Loop{}
	}
	return *c.wanted.Loop
}

// halfOf returns the beats before the second chord of a bar, as the conductor counts
// them (recorder/src/conductor/chords.rs).
func halfOf(t recording.Tempo) float64 { return float64((t.Beats + 1) / 2) }

// inSecondHalf reports whether the bar is in its second half, as far as anybody knows.
func (h conductorHearing) inSecondHalf(now time.Time) bool {
	return !h.beatsAt.IsZero() && h.over(now) >= halfOf(h.tempo)
}

// placeInLoop returns which bar of the loop plays, from 0, and -1 for none. A bar
// before the first one of the loop is in no loop.
func placeInLoop(l recording.Loop, heard conductorHearing) int {
	first := 1
	if l.Begins != nil && l.Begins.StartAt == heard.run {
		first = l.Begins.Bar
	}
	if len(l.Bars) == 0 || !heard.goes() || heard.bar < first {
		return -1
	}
	return (heard.bar - first) % len(l.Bars)
}

// writeLoop writes the whole loop. The API server merges a patch into what is there, so
// every field that the loop doesn't have is null.
func (p *pages) writeLoop(l recording.Loop) {
	if p.saving.ended != nil && l.Learn == nil {
		// Somebody can change a loop that isn't saved yet.
		p.saving.ended.loop = l
	}
	fields := map[string]any{"bars": nil, "begins": nil, "learn": nil, "off": nil}
	if len(l.Bars) > 0 {
		fields["bars"] = l.Bars
	}
	if l.Begins != nil {
		fields["begins"] = map[string]any{"startAt": l.Begins.StartAt, "bar": l.Begins.Bar}
	}
	if l.Learn != nil {
		learn := map[string]any{"startAt": l.Learn.StartAt, "bar": l.Learn.Bar, "length": l.Learn.Length, "heard": nil}
		if len(l.Learn.Heard) > 0 {
			learn["heard"] = l.Learn.Heard
		}
		fields["learn"] = learn
	}
	if l.Off {
		fields["off"] = true
	}
	if len(l.Bars) == 0 && l.Learn == nil {
		p.do(writeClock{Fields: map[string]any{"loop": nil}})
		return
	}
	p.do(writeClock{Fields: map[string]any{"loop": fields}})
}

// picturedLoop is the chord loop of the clock.
type picturedLoop struct {
	// Bars has the chords of each bar. A bar without one isn't known yet, and the
	// chord that goes on through an empty bar is there again.
	Bars [][]string `json:"bars"`
	// Now is the chord that plays, and Next the first other one after it.
	Now  *picturedChord `json:"now,omitempty"`
	Next *picturedChord `json:"next,omitempty"`
	// From and Until are when the lit bar begins and ends, as a time of the line. They are
	// absent while nobody knows.
	From  *float64 `json:"from,omitempty"`
	Until *float64 `json:"until,omitempty"`
	// Heard means that these are the last chords of a song and the next one, which don't
	// come around again. A bar without one is a place for a chord that nobody is sure of.
	Heard bool `json:"heard,omitempty"`
	// Name says whose chords these are, in the place of the tempo. It is empty for the loop.
	Name string `json:"name,omitempty"`
	// Off means that nobody plays the loop.
	Off bool `json:"off,omitempty"`
	// Taught means that somebody teaches it now.
	Taught bool            `json:"taught,omitempty"`
	Typing *picturedChoice `json:"typing,omitempty"`
}

// picturedChord is the place of a chord: its bar, and which one of that bar it is, both
// from 1.
type picturedChord struct {
	Bar   int `json:"bar"`
	Chord int `json:"chord"`
}

// picturedChoice is the bar that somebody changes, with what they typed. It can be the one
// after the last bar.
type picturedChoice struct {
	Bar  int    `json:"bar"`
	Text string `json:"text"`
}

// lineStep is how exact the times of the lit bar are. The clock of another program is never
// known to the millisecond, and nobody sees less than this.
const lineStep = 10 * time.Millisecond

// lasts says how long the lit bar has been there, and until when.
func (l *picturedLoop) lasts(f facts, from, until time.Time) {
	of := func(at time.Time) *float64 { return new(milliseconds(at.Sub(f.began).Round(lineStep))) }
	l.From, l.Until = of(from), of(until)
}

// barTimes returns when the bar of the clock began and when it ends, and false while
// nobody knows.
func (h conductorHearing) barTimes() (from, until time.Time, known bool) {
	if h.beatsAt.IsZero() || h.tempo.BeatsPerMinute <= 0 || h.tempo.Beats <= 0 {
		return time.Time{}, time.Time{}, false
	}
	from = h.beatsAt.Add(-time.Duration(h.beats * 60 / h.tempo.BeatsPerMinute * float64(time.Second)))
	return from, from.Add(lengthOfBar(h.tempo)), true
}

// drawLoop returns nil without chords that somebody can see. While the clock stands, a
// song from the phone is what people play along to, and not the loop of before.
func (p *pages) drawLoop(f facts) *picturedLoop {
	loop := p.loopNow(f)
	if loop.Learn != nil {
		return p.drawTeaching(f, *loop.Learn)
	}
	if p.chords == nil && (len(loop.Bars) == 0 || !p.clockGoes(f)) {
		if song := p.drawPlayedSong(f); song != nil {
			return song
		}
	}
	if len(loop.Bars) == 0 && p.chords == nil {
		return nil
	}
	drawn := &picturedLoop{Bars: barsOfLoop(loop.Bars), Off: loop.Off}
	if p.chords != nil {
		drawn.Typing = &picturedChoice{Bar: p.chords.bar + 1, Text: p.chords.shown()}
	}
	heard := f.clock.heard()
	at := placeInLoop(loop, heard)
	switch {
	case loop.Off || len(loop.Bars) == 0:
	case at >= 0:
		drawn.Now = &picturedChord{Bar: at + 1, Chord: 1}
		if len(drawn.Bars[at]) == 2 && heard.inSecondHalf(f.now) {
			drawn.Now.Chord = 2
		}
		drawn.lastsABar(f)
		if heard.state == clockRunning {
			drawn.Next = nextChord(drawn.Bars, *drawn.Now)
		}
	case heard.goes() && heard.bar == 0:
		drawn.Next = &picturedChord{Bar: 1, Chord: 1}
	}
	return drawn
}

// lastsABar is for a lit bar of the clock.
func (l *picturedLoop) lastsABar(f facts) {
	if from, until, known := f.clock.heard().barTimes(); known {
		l.lasts(f, from, until)
	}
}

// barsOfLoop splits the bars of a loop. In an empty one, the chord before goes on, also
// from the end of the loop into its beginning.
func barsOfLoop(bars []string) [][]string {
	out, last := make([][]string, len(bars)), ""
	for _, bar := range bars {
		if names := strings.Fields(bar); len(names) > 0 {
			last = names[len(names)-1]
		}
	}
	for index, bar := range bars {
		out[index] = strings.Fields(bar)
		if names := out[index]; len(names) > 0 {
			last = names[len(names)-1]
		} else if last != "" {
			out[index] = []string{last}
		}
	}
	return out
}

// nextChord returns the first chord after one that has another name, or nil when
// the whole loop is one chord.
func nextChord(bars [][]string, now picturedChord) *picturedChord {
	plays := bars[now.Bar-1]
	if len(plays) < now.Chord {
		return nil
	}
	name, at := plays[now.Chord-1], now
	for range 2 * len(bars) {
		if at.Chord++; at.Chord > len(bars[at.Bar-1]) {
			at = picturedChord{Bar: at.Bar%len(bars) + 1, Chord: 1}
		}
		if names := bars[at.Bar-1]; len(names) >= at.Chord && names[at.Chord-1] != name {
			return &at
		}
	}
	return nil
}

// loopActions adds the keys of the loop.
func (p *pages) loopActions(f facts, actions map[string]action) {
	loop, heard := p.loopNow(f), f.clock.heard()
	if loop.Learn != nil {
		actions["l"], actions["backspace"] = p.endTeaching, p.endTeaching
		actions["left"], actions["right"] = p.changeLength(-1), p.changeLength(1)
		if !p.help {
			actions["esc"] = p.giveUp
		}
		return
	}
	if heard.state != clockStopping && (!p.clock.waits() || !p.clock.stops) {
		actions["backspace"] = p.teach
		actions["l"] = p.teach
	}
	if len(loop.Bars) > 0 {
		teach := actions["l"]
		actions["l"] = func(f facts, k keyPress) {
			switch {
			case k.shift:
				p.switchLoop(f)
			case teach != nil:
				teach(f, k)
			}
		}
	}
	actions["left"], actions["right"] = p.chooseBar(-1), p.chooseBar(1)
}

// switchLoop turns the loop off, or on again.
func (p *pages) switchLoop(f facts) {
	loop := p.loopNow(f)
	loop.Off = !loop.Off
	p.writeLoop(loop)
}

func (p *pages) loopHelp(f facts) []keyWords {
	loop := p.loopNow(f)
	if loop.Learn != nil {
		return []keyWords{
			{"l", "l", "end the loop with this bar"}, {"backspace", "backspace", "end the loop with this bar"},
			{"left", "← →", "a shorter or a longer loop"},
		}
	}
	list := []keyWords{
		{"l", "l", "teach a loop of chords on the keyboard"}, {"backspace", "backspace", "teach a loop of chords on the keyboard"},
	}
	if len(loop.Bars) > 0 {
		does := "play without the loop"
		if loop.Off {
			does = "play with the loop again"
		}
		list = append(list, keyWords{"l", "shift l", does})
	}
	return append(list, keyWords{"left", "← →", "choose a bar, and type its chord"})
}
