package main

// Teaching the clock a loop: somebody presses L and plays, and each half of a bar gets
// the chord that they held for most of it. spec.clock.loop.learn says so for everybody
// else, and the loop of before stays in bars until the last bar is over.
//
// The chords are those of spec.chords.inputs: for each half, of the first input that had one. The
// page has the bars, so it asks each input for the chord of a stretch of time. An input with
// keys knows it at once, and one with only its sound up to a second later. So the last halves are
// heard again and again until then, also after the end of the loop.

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// inputsComeBack is how long nobody can hear any input while somebody teaches, as when a
	// connection breaks.
	inputsComeBack = 2 * time.Second

	// surelyKnown is how long after a half its chord can still get its name.
	surelyKnown = 2 * time.Second
)

// taught is what the page heard of a loop that somebody teaches.
type taught struct {
	begins recording.LoopBegin
	// half counts the halves of the bars from the first one, and from is when the
	// one that plays began.
	half int
	from time.Time
	// chords has a name for each half that is over, and it's empty when nobody played. times
	// has when that was, and only zeros for a half that another control heard.
	chords []string
	times  []halfTime
	// lost means that some bars were over before this program heard anything, and that the
	// Recorder doesn't have them.
	lost bool
}

type halfTime struct{ from, to time.Time }

// add takes the half that is over.
func (t *taught) add(f facts, from, to time.Time) {
	name, _ := f.chords.within(from, to, f.now)
	t.chords, t.times = append(t.chords, name), append(t.times, halfTime{from, to})
}

// hearAgain asks for the chords of the last halves again.
func (t *taught) hearAgain(f facts) {
	for index, each := range t.times {
		if f.now.Sub(each.to) >= surelyKnown {
			continue
		}
		if name, _ := f.chords.within(each.from, each.to, f.now); name != "" {
			t.chords[index] = name
		}
	}
}

// knows reports whether no half can get another name any more. Keys have theirs at once.
func (t *taught) knows(f facts) bool {
	bySound := slices.ContainsFunc(f.chords, func(c songChords) bool { return c.keys == nil && c.isThere(f.now) })
	return !bySound || !slices.ContainsFunc(t.times, func(h halfTime) bool { return f.now.Sub(h.to) < surelyKnown })
}

// bars returns what the halves are as bars of a loop. The last one can be half over.
func (t *taught) bars() []string {
	bars, last := []string{}, ""
	for index := 0; index < len(t.chords); index += 2 {
		first, second := t.chords[index], ""
		if index+1 < len(t.chords) {
			second = t.chords[index+1]
		}
		bar := first
		switch {
		case second == "" || second == first:
		case first == "" && (last == "" || last == second):
			bar = second
		case first == "":
			bar = last + " " + second
		default:
			bar = first + " " + second
		}
		if names := strings.Fields(bar); len(names) > 0 {
			last = names[len(names)-1]
		}
		bars = append(bars, bar)
	}
	return bars
}

// teach begins a new loop with the next bar. When the clock stands, it starts, and the
// loop begins after the count-in.
func (p *pages) teach(f facts, _ keyPress) {
	if f.now.Before(p.teachesAt) {
		return
	}
	if len(f.chords) == 0 {
		p.complain(f, "The Recorder has no inputs for chords, so nobody hears yours. Press → to type them, or set spec.chords.inputs")
		return
	}
	if !f.chords.areThere(f.now) {
		p.complain(f, "Nobody hears "+f.chords.names()+" now. The condition ChordsReady says why. Press → to type your chords")
		return
	}
	loop, heard := p.loopNow(f), f.clock.heard()
	learn := recording.Learn{LoopBegin: recording.LoopBegin{StartAt: heard.run, Bar: heard.bar + 1}, Length: usualLoop}
	if len(loop.Bars) > 0 {
		learn.Length = len(loop.Bars)
	}
	switch {
	case heard.state == "" && f.clock.wanted.StartAt != "" && !f.clock.isUnseen():
		p.complain(f, "The screen doesn't know yet whether the clock runs. Try again in a moment")
		return
	case !p.clockGoes(f):
		if f.clock.isUnseen() {
			p.complain(f, "The screen can't see the bars, so nobody can teach a loop. The condition ClockReady says why")
			return
		}
		run, starts := p.startClock(f)
		if !starts {
			return
		}
		learn.LoopBegin = recording.LoopBegin{StartAt: run, Bar: 1}
	case heard.state == clockRunning && heard.bar < 0:
		p.complain(f, "The screen doesn't know which bar plays. Try again in the next bar")
		return
	case heard.state != clockRunning:
		// It starts now.
		learn.LoopBegin = recording.LoopBegin{StartAt: f.clock.wanted.StartAt, Bar: 1}
	}
	if ended := p.saving.ended; ended != nil && ended.of == learn.LoopBegin {
		// Somebody gave it up in this bar, and the Recorder may not know that yet.
		p.saving.ended = nil
	}
	// A loop that is off stays off until the new one is complete.
	loop.Learn = &learn
	p.writeLoop(loop)
	p.taught, p.late, p.deafSince, p.teachesAt = nil, nil, time.Time{}, f.now.Add(twicePressed)
}

// placeTaught returns the bar of a loop that somebody teaches, from 0, and false before
// the first one and while nobody knows it.
func placeTaught(l recording.Learn, heard conductorHearing) (int, bool) {
	if heard.run != l.StartAt || heard.state != clockRunning && heard.state != clockStopping || heard.bar < l.Bar {
		return 0, false
	}
	return heard.bar - l.Bar, true
}

// endTeaching ends the loop with the bar that plays. In the first half beat of a bar it
// ends with the one before, because people press on the beat. Before the first bar, it
// takes the L back.
func (p *pages) endTeaching(f facts, k keyPress) {
	if f.now.Before(p.teachesAt) {
		return
	}
	p.teachesAt = f.now.Add(twicePressed)
	loop, heard := p.loopNow(f), f.clock.heard()
	at, plays := placeTaught(*loop.Learn, heard)
	if !plays {
		p.giveUp(f, k)
		return
	}
	length := at + 1
	if at > 0 && !heard.beatsAt.IsZero() && heard.over(k.when(f.now)) < .5 {
		length = at
	}
	p.setLength(loop, length)
}

func (p *pages) setLength(loop recording.Loop, length int) {
	if length == loop.Learn.Length {
		return
	}
	learn := *loop.Learn
	learn.Length, learn.Heard = length, learn.Heard[:min(length, len(learn.Heard))]
	loop.Learn = &learn
	p.writeLoop(loop)
}

// changeLength makes the loop longer or shorter, but never shorter than what is played.
func (p *pages) changeLength(by int) action {
	return func(f facts, _ keyPress) {
		loop := p.loopNow(f)
		at, _ := placeTaught(*loop.Learn, f.clock.heard())
		p.setLength(loop, min(max(loop.Learn.Length+by, at+1), longestLoop))
	}
}

// giveUp leaves the loop as it was before L.
func (p *pages) giveUp(f facts, _ keyPress) {
	p.dropTeaching(f)
	p.teachesAt = f.now.Add(twicePressed)
}

func (p *pages) dropTeaching(f facts) {
	loop := p.loopNow(f)
	of := loop.Learn.LoopBegin
	loop.Learn = nil
	p.endTeachingWith(f, of, loop)
}

// leaveTeaching is for J while the API server refuses the writes. The clock goes on then, and
// so would the teaching. In the last bar it ends by itself.
func (p *pages) leaveTeaching(f facts) {
	learn := p.loopNow(f).Learn
	if learn == nil || p.saving.failures == 0 {
		return
	}
	if at, _ := placeTaught(*learn, f.clock.heard()); at < learn.Length-1 {
		p.dropTeaching(f)
	}
}

// followTeaching hears the chords, and writes the loop after its last bar. It also does
// that for a loop that somebody else began to teach.
func (p *pages) followTeaching(f facts) {
	loop, heard := p.loopNow(f), f.clock.heard()
	if loop.Learn == nil {
		p.taught = nil
		p.correctTaught(f, loop)
		return
	}
	learn := *loop.Learn
	stood := heard.state == clockStopped && (heard.run == learn.StartAt || p.clock.run == learn.StartAt && !p.clock.waits())
	if last := heard.goes() && heard.run == learn.StartAt; stood || f.clock.wanted.StartAt != learn.StartAt && !last {
		p.clockLeft(f, loop)
		return
	}
	if p.inputsGone(f) {
		p.dropWithoutInputs(f, loop)
		return
	}
	at, plays := placeTaught(learn, heard)
	if !plays {
		return
	}
	half, from := 2*at, f.now
	if !heard.beatsAt.IsZero() && heard.tempo.BeatsPerMinute > 0 {
		over := heard.over(f.now)
		if over >= halfOf(heard.tempo) && heard.tempo.Beats > 1 {
			half, over = half+1, over-halfOf(heard.tempo)
		}
		from = from.Add(-time.Duration(over * 60 / heard.tempo.BeatsPerMinute * float64(time.Second)))
	}
	if p.taught == nil || p.taught.begins != learn.LoopBegin {
		// After a restart of control, the bars before are in the Recorder. The ones that the
		// API server refused until then are nowhere.
		p.taught = &taught{begins: learn.LoopBegin, half: half, from: from, chords: halvesOf(learn.Heard, half), times: make([]halfTime, half), lost: len(learn.Heard) < min(at, learn.Length)}
	}
	t := p.taught
	if half > t.half && t.half < 2*learn.Length {
		if !f.chords.areThere(f.now) {
			// The chord of this half is there again when an input is.
			return
		}
		early := earlyOf(heard.tempo)
		t.add(f, t.from.Add(-early), from.Add(-early))
		for len(t.chords) < half {
			t.chords, t.times = append(t.chords, ""), append(t.times, halfTime{})
		}
		t.half, t.from = half, from
	}
	t.hearAgain(f)
	if at >= learn.Length {
		p.learned(f, loop)
		return
	}
	if bars := t.bars(); !slices.Equal(bars, learn.Heard) && !p.saving.waits(f.now) {
		learn.Heard = bars
		loop.Learn = &learn
		p.writeLoop(loop)
	}
}

// inputsGone reports that nobody hears any input for a while. A connection can end for a moment.
func (p *pages) inputsGone(f facts) bool {
	if f.chords.areThere(f.now) {
		p.deafSince = time.Time{}
		return false
	}
	if p.deafSince.IsZero() {
		p.deafSince = f.now
	}
	return f.now.Sub(p.deafSince) >= inputsComeBack
}

func (p *pages) dropWithoutInputs(f facts, loop recording.Loop) {
	p.dropTeaching(f)
	if len(f.chords) == 0 {
		p.complain(f, "The Recorder has no inputs for chords any more. "+whatStays(loop, "Press → to type them"))
		return
	}
	p.complain(f, "Nobody hears "+f.chords.names()+" any more. "+whatStays(loop, "Press L to try again"))
}

// clockLeft is for a clock that stopped, or that somebody started again. A loop whose last
// bar was heard is complete.
func (p *pages) clockLeft(f facts, loop recording.Loop) {
	if t := p.taught; t != nil && t.begins == loop.Learn.LoopBegin && t.half >= 2*(loop.Learn.Length-1) {
		if p.inputsGone(f) {
			// The end of the loop is missing.
			p.dropWithoutInputs(f, loop)
			return
		}
		if !f.chords.areThere(f.now) {
			return
		}
		if t.half < 2*loop.Learn.Length {
			t.add(f, t.from, f.now)
			t.half++
		}
		t.hearAgain(f)
		p.learned(f, loop)
		return
	}
	p.dropTeaching(f)
	if p.complaint == "" {
		p.complain(f, "The clock stopped before the loop was complete. "+whatStays(loop, "Press L to try again"))
	}
}

// learned writes the loop that somebody taught.
func (p *pages) learned(f facts, loop recording.Loop) {
	learn, t := *loop.Learn, p.taught
	bars, lost := t.barsOf(learn.Length), t.lost
	if !hasChord(bars) && !t.knows(f) {
		// A chord can still get its name.
		return
	}
	// Somebody who wanted to end it here presses a little late, and would begin another one.
	p.teachesAt = f.now.Add(endedAlone)
	if !hasChord(bars) {
		p.dropTeaching(f)
		p.complain(f, "No chord was heard in "+barsWord(learn.Length)+". "+whatStays(loop, "Press L to try again"))
		return
	}
	p.endTeachingWith(f, learn.LoopBegin, recording.Loop{Bars: bars, Begins: &learn.LoopBegin})
	p.late = &lateChords{taught: t, bars: bars}
	if lost {
		p.complain(f, "A part of the loop got lost. Press ← to type it")
	}
}

func (t *taught) barsOf(length int) []string {
	bars := t.bars()
	return bars[:min(length, len(bars))]
}

func hasChord(bars []string) bool {
	return slices.ContainsFunc(bars, func(bar string) bool { return bar != "" })
}

// lateChords is a loop that is complete and plays, whose last chords can still get a name.
type lateChords struct {
	taught *taught
	// bars is what the loop has of it so far.
	bars []string
}

// correctTaught puts the chords into the loop whose names came after its last bar. The Sequencers
// don't wait for them. When somebody else changed the loop meanwhile, theirs stays.
func (p *pages) correctTaught(f facts, loop recording.Loop) {
	switch late := p.late; {
	case late == nil || f.clock.unwritten:
	case late.taught.knows(f) || !slices.Equal(loop.Bars, late.bars):
		p.late = nil
	case !p.saving.waits(f.now):
		late.taught.hearAgain(f)
		if bars := late.taught.barsOf(len(late.bars)); !slices.Equal(bars, late.bars) {
			late.bars, loop.Bars = bars, bars
			p.writeLoop(loop)
		}
	}
}

// whatStays says what the clock has when nobody taught it anything.
func whatStays(loop recording.Loop, otherwise string) string {
	if len(loop.Bars) == 0 {
		return otherwise
	}
	return "The old loop stays"
}

func barsWord(count int) string {
	if count == 1 {
		return "1 bar"
	}
	return strconv.Itoa(count) + " bars"
}

// halvesOf returns the first halves of what was heard already.
func halvesOf(bars []string, halves int) []string {
	out := []string{}
	for _, bar := range bars {
		names := strings.Fields(bar)
		switch len(names) {
		case 0:
			out = append(out, "", "")
		case 1:
			out = append(out, names[0], "")
		default:
			out = append(out, names[0], names[1])
		}
	}
	for len(out) < halves {
		out = append(out, "")
	}
	return out[:halves]
}

// earlyOf is how early a chord can come and still belong to the half bar that follows,
// because people play into the beat: an eighth, but at most a quarter of the shorter half.
// Otherwise a chord on the beat of a short half would fill no more than half of its time.
func earlyOf(t recording.Tempo) time.Duration {
	if t.BeatsPerMinute <= 0 || t.Unit <= 0 {
		return 0
	}
	half := halfOf(t)
	if other := float64(t.Beats) - half; other > 0 {
		half = min(half, other)
	}
	beats := min(float64(t.Unit)/8, half/4)
	return time.Duration(60 / t.BeatsPerMinute * beats * float64(time.Second))
}

// drawTeaching shows what was heard so far, and what somebody plays now.
func (p *pages) drawTeaching(f facts, learn recording.Learn) *picturedLoop {
	drawn := &picturedLoop{Bars: make([][]string, learn.Length), Taught: true}
	for index := range drawn.Bars {
		drawn.Bars[index] = []string{}
	}
	heard := f.clock.heard()
	at, plays := placeTaught(learn, heard)
	if !plays {
		drawn.Next = &picturedChord{Bar: 1, Chord: 1}
		return drawn
	}
	if at >= learn.Length {
		return drawn
	}
	drawn.Now = &picturedChord{Bar: at + 1, Chord: 1}
	drawn.lastsABar(f)
	if p.taught == nil {
		return drawn
	}
	halves := slices.Clone(p.taught.chords)
	if len(halves) == p.taught.half {
		if name, lasted := f.chords.within(p.taught.from.Add(-earlyOf(heard.tempo)), f.now, f.now); lasted >= surelyHeld {
			halves = append(halves, name)
		}
	}
	for index, bar := range (&taught{chords: halves}).bars() {
		if index < learn.Length {
			drawn.Bars[index] = strings.Fields(bar)
		}
	}
	drawn.Now.Chord = max(1, len(drawn.Bars[at]))
	return drawn
}

// teachingFoot has the keys of the loop. The others still work, and are in the list of all
// keys.
func teachingFoot(page *picturedPage, learn recording.Learn, actions map[string]action) {
	page.hint(true, "l", "end here")
	page.hint(true, "← →", barsWord(learn.Length))
	page.hint(actions["esc"] != nil, "esc", "give up")
}
