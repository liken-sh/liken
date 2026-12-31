package main

// The clock of the room on the live view: its keys, the rows of the Sequencers
// that follow it, and where the bar is. A key writes a field of the Recorder or of
// a Sequencer and nothing else, so kubectl can do the same. A Recorder without
// spec.clock has none of this.

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// clockPatience is how long J waits for the clock to do what it asked for.
	clockPatience = 5 * time.Second

	// clockQuiet is how long the keys of the tempo have to rest until the tempo is
	// written, so that a tempo which somebody looks for is one change.
	clockQuiet = 300 * time.Millisecond

	// clockForgotten is how long a room can be empty until its clock stops.
	clockForgotten = 30 * time.Minute
)

// clockCondition says whether the Recorder can start its clock.
const clockCondition = "ClockReady"

// synthesizerSound says on which tracks people hear a Synthesizer.
type synthesizerSound struct {
	synthesizer string
	tracks      []string
}

// clockFacts is what the page knows about the clock. The fields that a key
// changed have their new values already (specwrites.go).
type clockFacts struct {
	// wanted is nil without spec.clock.
	wanted *recording.Clock
	ready  conditions.Condition
	// status is what the operator wrote, and conductor what the conductor says
	// itself, which has the bar.
	status    *recording.ClockStatus
	conductor conductorHearing
	// unwritten means that a change of a key is on its way to the Recorder, or that the
	// watch doesn't show it yet.
	unwritten bool

	// sequencers are the ones that follow the clock, in the order of their rows. kind says
	// whether the cluster has any.
	sequencers []sequencer
	kind       kindSeen
	// returns has the instruments of the Studio that are a Synthesizer, in its order.
	returns []synthesizerSound

	// sounds means that a person can be making a sound, and playedAt is when a key of
	// a keyboard last moved. bySequencers has the tracks whose sound is certainly a
	// Sequencer's (sequencersound.go).
	sounds       bool
	playedAt     time.Time
	bySequencers []string
}

// heard returns what the clock does. Without a connection to the conductor, the
// status has it a little later, and without the bar. The operator can lose the
// conductor at the same time.
func (c clockFacts) heard() conductorHearing {
	if c.conductor.state != "" && c.conductor.lostAt.IsZero() || c.status == nil {
		return c.conductor
	}
	heard := conductorHearing{state: clockStopped, run: c.status.StartAt, reason: c.status.Reason, message: c.status.Message, tempo: c.status.Tempo, bar: -1}
	if c.status.Running {
		heard.state = clockRunning
	}
	return heard
}

// isUnseen reports that nobody knows what the clock does. Its keys only write fields
// of the Recorder, so they work all the same.
func (c clockFacts) isUnseen() bool {
	return c.heard().state == "" && c.ready.Reason == reasonConductorUnreachable
}

// stopsWithJ reports whether J stops the clock. Of an unseen one, only the last start
// is known.
func (c clockFacts) stopsWithJ() bool {
	return c.heard().goes() || c.isUnseen() && c.wanted.StartAt != ""
}

// tempo is the one that somebody chose, or the usual one.
func (c clockFacts) tempo() recording.Tempo {
	if c.wanted == nil {
		return recording.UsualTempo
	}
	return c.wanted.Or(recording.UsualTempo)
}

// roomClock is the state of the page about the clock.
type roomClock struct {
	// until ends the wait of J, and is zero while nobody waits. stops means that J was
	// to stop the clock, and run is the startAt of a start until the clock ran.
	until time.Time
	stops bool
	run   string
	// deafUntil is when J works again. A second press right after one is a mistake.
	deafUntil time.Time
	// fault is the run and the reason of the last fault, which was there already
	// when the page began if looked was false.
	fault  string
	looked bool

	// changed is the Sequencer whose pattern a key changed last.
	changed string

	// meterFrom is the tempo from before R, and meterTo what the last R made of it.
	// So R leads back to it, also when a tempo on the way was at its limit.
	meterFrom, meterTo recording.Tempo

	taps []time.Time
	// usedAt is when there was last a sign of somebody.
	usedAt time.Time
}

func (c *roomClock) waits() bool { return !c.until.IsZero() }

// due returns the time until the wait of J is over, or the one for a second tap.
func (c *roomClock) due(now time.Time) (time.Duration, bool) {
	if len(c.taps) == 1 && c.tapping(now) {
		return c.taps[0].Add(tapsApart).Sub(now) + time.Millisecond, true
	}
	return max(c.until.Sub(now), time.Millisecond), c.waits()
}

// clockGoes reports whether the clock runs, or will in a moment.
func (p *pages) clockGoes(f facts) bool {
	return f.clock.wanted != nil && (f.clock.heard().goes() || p.clock.waits() && !p.clock.stops)
}

func (p *pages) clockActions(f facts, actions map[string]action) {
	if f.clock.wanted == nil {
		return
	}
	heard := f.clock.heard()
	if !p.clock.waits() && heard.state != clockStopping {
		actions["j"] = p.pressClock
	}
	if target, _ := p.patternTarget(f); target != nil {
		actions["["], actions["]"] = p.changePattern(-1), p.changePattern(1)
	}
	p.loopActions(f, actions)
	if !heard.goes() {
		return
	}
	step := func(by float64) action {
		return func(f facts, k keyPress) {
			change := by
			if k.shift {
				change *= 10
			}
			p.setClockTempo(f, f.clock.tempo().BeatsPerMinute+change, clockQuiet)
		}
	}
	actions["-"], actions["="] = step(-1), step(1)
	if p.loopNow(f).Learn == nil {
		// Another meter or another tempo would leave nothing of the chords that somebody
		// holds now.
		actions["b"], actions["r"] = p.tapClock, p.changeMeter
	}
}

// pressClock starts the clock, or stops it at the end of the bar. The start is the
// present time, which the conductor accepts once, so a request that arrives twice
// starts it once.
func (p *pages) pressClock(f facts, _ keyPress) {
	if f.now.Before(p.clock.deafUntil) {
		return
	}
	if f.clock.stopsWithJ() {
		p.leaveTeaching(f)
		// Without the conductor, the end of the last bar is the first sign. That bar can
		// have the tempo from before the last key.
		bar := max(lengthOfBar(f.clock.tempo()), lengthOfBar(f.clock.heard().tempo))
		p.clock.until, p.clock.stops, p.clock.deafUntil = f.now.Add(bar+clockPatience), true, f.now.Add(twicePressed)
		p.do(writeClock{Fields: map[string]any{"startAt": nil}})
		switch {
		case f.clock.isUnseen():
			p.complain(f, "The clock stops at the end of the bar, if it runs. "+cantSeeClock)
		case f.clock.conductor.deaf:
			p.complain(f, "The clock stops when its program answers again")
		}
		return
	}
	if _, starts := p.startClock(f); !starts {
		return
	}
	switch {
	case f.clock.isUnseen():
		p.complain(f, "The clock starts. "+cantSeeClock)
	case f.clock.kind == kindMissing:
		p.complain(f, "The clock starts, but nothing plays on it. Install midi-operator, and create a Sequencer")
	case f.clock.kind == kindThere && len(f.clock.sequencers) == 0:
		p.complain(f, "The clock starts, but nothing plays on it. Create a Sequencer with spec.clock: "+f.clock.wanted.Name)
	case f.splits:
		p.complain(f, "The song from the phone sends no beat, so the drums and the click don't follow it")
	}
}

// startClock starts the clock now, and returns its startAt. When it can't start, it says
// why and returns false.
func (p *pages) startClock(f facts) (run string, starts bool) {
	// An operator that can't reach the conductor says that it isn't ready, and the
	// conductor reads the Recorder all the same.
	if ready := f.clock.ready; ready.Status != conditions.True && ready.Reason != reasonConductorUnreachable {
		p.complain(f, cantStartClock(ready))
		return "", false
	}
	run = f.now.UTC().Format("2006-01-02T15:04:05.000Z")
	p.clock.until, p.clock.stops, p.clock.run = f.now.Add(clockPatience), false, run
	p.clock.deafUntil = f.now.Add(twicePressed)
	p.do(writeClock{Fields: map[string]any{"startAt": run, "stopImmediately": nil}})
	return run, true
}

// cantSeeClock is for a clock that starts and stops as always, and says nothing.
const cantSeeClock = "The screen can't see it: the condition ClockReady says why"

func cantStartClock(ready conditions.Condition) string {
	if ready.Message == "" {
		return "The clock can't start: the Recorder has no " + clockCondition + " condition yet. Check that recording-operator runs the same release as this screen"
	}
	if ready.Reason == reasonPlaybackNotReady {
		return "The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in"
	}
	return "The clock can't start. " + ready.Message
}

func (p *pages) setClockTempo(f facts, beatsPerMinute float64, quiet time.Duration) {
	now := f.clock.tempo()
	beatsPerMinute = tempoOfKeys(beatsPerMinute, now.BeatsPerMinute, now.Unit)
	// Somebody chose another speed, so R doesn't lead back to the one of before.
	p.clock.meterTo = recording.Tempo{}
	p.do(writeClock{Fields: map[string]any{"beatsPerMinute": beatsPerMinute}, Quiet: quiet})
}

// changeMeter goes to the next meter. An eighth stays as long as it was, because the
// music goes on at its speed, so the number changes where the beats become others.
func (p *pages) changeMeter(f facts, _ keyPress) {
	now, c := f.clock.tempo(), &p.clock
	if now != c.meterTo {
		c.meterFrom = now
	}
	next := recording.Tempo{}
	next.Beats, next.Unit = nextMeter(now.Beats)
	next.BeatsPerMinute = min(max(c.meterFrom.BeatsPerMinute*float64(next.Unit)/float64(c.meterFrom.Unit), slowestTempo), fastestTempo)
	fields := map[string]any{"beats": next.Beats, "unit": next.Unit}
	if next.BeatsPerMinute != now.BeatsPerMinute {
		fields["beatsPerMinute"] = next.BeatsPerMinute
	}
	c.meterTo = next
	p.do(writeClock{Fields: fields, Quiet: clockQuiet})
}

// tapClock sets the tempo from the time between the taps. It is written when the
// next tap doesn't come.
func (p *pages) tapClock(f facts, k keyPress) {
	at := k.when(f.now)
	if last := len(p.clock.taps) - 1; last >= 0 && at.Before(p.clock.taps[last]) {
		// Somebody else tapped on the keyboard since the hit.
		return
	}
	if !p.clock.tapping(at) {
		p.clock.taps = nil
	}
	taps := append(p.clock.taps, at)
	p.clock.taps = taps[max(0, len(taps)-tapsCount):]
	if beats := len(p.clock.taps) - 1; beats > 0 {
		each := at.Sub(p.clock.taps[0]) / time.Duration(beats)
		p.setClockTempo(f, 60/each.Seconds(), min(max(each*3/2, clockQuiet), tapsApart))
	}
}

// tapping reports whether another tap would count.
func (c *roomClock) tapping(now time.Time) bool {
	return len(c.taps) > 0 && now.Sub(c.taps[len(c.taps)-1]) <= tapsApart
}

func (p *pages) muteSequencer(s sequencer) {
	p.do(writeSequencer{Name: s.Metadata.Name, UID: s.Metadata.UID, Fields: map[string]any{"muted": !s.Spec.Muted}})
}

// leaveClock stops the clock at once for a song that somebody opens, because the
// count-in of the song can follow right away.
func (p *pages) leaveClock(f facts) {
	if p.clockGoes(f) || f.clock.wanted != nil && f.clock.stopsWithJ() {
		p.stopClockNow()
	}
}

// clockUnwritten takes the fields that keys and the page changed for nothing, and the reason.
func (p *pages) clockUnwritten(f facts, why string, fields map[string]any) {
	startAt, pressed := fields["startAt"]
	if pressed {
		p.clock.until = time.Time{}
	}
	p.saving.failed(f.now)
	reason := strings.TrimSuffix(why, " Try again")
	switch {
	case p.saving.ended == nil && p.loopNow(f).Learn == nil:
		p.complain(f, why)
	case pressed:
		// The page writes only the loop again, and says so after this.
		did := "start"
		if startAt == nil {
			did = "stop"
		}
		p.saving.pressed = "The clock didn't " + did + ". Press J to try again. " + reason
		p.complain(f, p.saving.pressed)
	case p.saving.pressed != "" && p.complaint == p.saving.pressed:
	default:
		p.saving.says = "The loop isn't saved yet, and the screen tries again. " + reason
		p.complain(f, p.saving.says)
	}
}

// clockWritten takes a write that worked. What the page said about the ones before is over.
func (p *pages) clockWritten() {
	if p.saving.says != "" && p.complaint == p.saving.says {
		p.complaint = ""
	}
	p.saving.failures, p.saving.says = 0, ""
}

func (p *pages) stopClockNow() {
	p.clock.until = time.Time{}
	p.do(writeClock{Fields: map[string]any{"startAt": nil, "stopImmediately": true}})
}

// followClock ends the wait of J, says when something is wrong, and stops a clock
// that somebody forgot.
func (p *pages) followClock(f facts) {
	if f.clock.wanted == nil {
		p.clock = roomClock{}
		return
	}
	heard, c := f.clock.heard(), &p.clock
	fault := ""
	if heard.reason != "" && !heard.goes() {
		fault = heard.run + " " + heard.reason
	}
	// The answer to J can come long after the wait, when nobody heard the clock.
	ours := c.run != "" && !c.stops && heard.run == c.run
	news := fault != "" && fault != c.fault && (c.looked || ours)
	if heard.reason == "StartExpired" || heard.reason == "StartTooEarly" {
		// A conductor that begins refuses the start of an earlier day too, and nobody
		// waits for that one.
		news = news && ours
	}
	if heard.goes() && heard.run == c.run {
		c.run = ""
	}
	if heard.state != "" {
		c.fault, c.looked = fault, true
	}
	if news {
		c.until = time.Time{}
		p.complain(f, clockFault(heard))
	}
	switch {
	case !c.waits():
	case c.stops && (!heard.goes() || heard.state == clockStopping), !c.stops && heard.goes():
		// Also when it was somebody else's start.
		c.until = time.Time{}
	case f.now.Before(c.until):
	case f.clock.isUnseen() || !heard.lostAt.IsZero():
		c.until = time.Time{} // Nobody knows whether it did.
	case c.stops:
		c.until = time.Time{}
		p.complain(f, "The clock didn't stop. Press J to try again")
	default:
		c.until = time.Time{}
		p.complain(f, "The clock didn't start in 5 seconds. Press J to try again")
	}

	if f.clock.playedAt.After(c.usedAt) {
		c.usedAt = f.clock.playedAt
	}
	if !heard.goes() || f.clock.sounds || c.usedAt.IsZero() {
		c.usedAt = f.now
	}
	if f.now.Sub(c.usedAt) >= clockForgotten {
		c.usedAt = f.now
		p.stopClockNow()
		p.complain(f, "The clock stopped after 30 minutes without playing")
	}
}

// clockFault says why the clock doesn't run although nobody stopped it.
func clockFault(heard conductorHearing) string {
	switch heard.reason {
	case "StartExpired":
		return "The clock didn't start: the start arrived too late. Press J to try again"
	case "StartTooEarly":
		return "The clock didn't start: the clocks of the machines differ by more than 10 seconds. Set the time of the machines"
	case "SinkMissing":
		return "The clock didn't start: the mixer doesn't answer. Check that it's on and that its USB cable is in, and press J"
	case "SinkLost":
		return "The clock stopped: the mixer went away. Check that it's on and that its USB cable is in, and press J"
	case "ConductorRestarted", "Ending":
		return "The clock stopped because its program started again. Press J to start it"
	}
	if heard.message == "" {
		return "The clock stopped: " + heard.reason + ". Press J to start it"
	}
	if first, _ := utf8.DecodeRuneInString(heard.message); unicode.IsUpper(first) {
		return "The clock stopped. " + heard.message
	}
	return "The clock stopped: " + heard.message
}

// picturedClock is where the clock is. Beat is 0 while nobody knows it.
type picturedClock struct {
	// Tempo is what the clock plays, and Place the bar or a word.
	Tempo string `json:"tempo"`
	Place string `json:"place"`
	Beat  int    `json:"beat,omitempty"`
	// CountIn means that the beats are counted for somebody who begins.
	CountIn bool `json:"countIn,omitempty"`
}

// drawClock returns nil while the clock stands.
func (p *pages) drawClock(f facts) *picturedClock {
	if !p.clockGoes(f) {
		return nil
	}
	heard, tempo := f.clock.heard(), f.clock.tempo()
	drawn := &picturedClock{Tempo: clockWordsOf(tempo), Place: "playing"}
	switch {
	case !heard.goes() || heard.state == clockStarting:
		drawn.Place = "starting"
		return drawn
	case heard.state == clockStopping:
		drawn.Place = "last bar"
	case heard.bar == 0:
		drawn.Place, drawn.CountIn = "count-in", true
	case heard.bar > 0:
		drawn.Place = "bar " + strconv.Itoa(heard.bar)
	}
	drawn.Beat = heard.beat(f.now)
	return drawn
}

// clockWordsOf returns a tempo and its meter, such as 120 bpm · 4/4.
func clockWordsOf(t recording.Tempo) string {
	return tempoWords(t.BeatsPerMinute) + " bpm · " + meterOf(t)
}

func meterOf(t recording.Tempo) string { return strconv.Itoa(t.Beats) + "/" + strconv.Itoa(t.Unit) }

func (p *pages) sequencerRow(f facts, s sequencer, cap string, lit bool) picturedRow {
	row := picturedRow{Kind: rowSequencer, Cap: cap, Name: s.Metadata.Name, Print: s.playing(f.clock.tempo()), Muted: s.Spec.Muted, Lit: lit}
	row.PlaysInto, row.Channel = f.clock.playsInto(s), s.Spec.Plays.Channel
	row.Note, row.Dim = s.unready(f.clock.tempo(), func(trouble string) string { return p.patternAdvice(f, s, trouble) })
	if ready, _ := conditions.Find(s.Status.Conditions, "Ready"); row.Dim && ready.Reason == "MeterNotPlayed" && !p.clockGoes(f) {
		// It hears of the new meter when the clock starts, and nothing starts before that.
		row.Note, row.Dim = "", false
	}
	return row
}

// clockFoot adds the keys of the clock. While it runs, the keys of the tempo have
// the places of the keys that select and mute, which still work. J names what it stops,
// because the space bar stops something else.
func (p *pages) clockFoot(f facts, page *picturedPage, actions map[string]action) {
	page.hint(actions["["] != nil, "[ ]", "pattern")
	does := "start the clock"
	if f.clock.stopsWithJ() {
		does = "stop the clock"
	}
	page.hint(actions["j"] != nil, "j", does)
}

func (p *pages) clockHelp(f facts) []keyWords {
	if f.clock.wanted == nil {
		return nil
	}
	starts := "start the clock, with one bar to count in"
	if f.clock.stopsWithJ() {
		starts = "stop the clock at the end of the bar"
	}
	return append([]keyWords{
		{"j", "j", starts}, {"[", "[ ]", p.patternHelp(f)}, {"[", "shift [ ]", "another style"},
		{"-", "− =", "slower or faster by 1"}, {"-", "shift − =", "by 10"}, {"b", "b", "tap the tempo"},
		{"r", "r", "another meter than " + meterOf(f.clock.tempo())},
	}, p.loopHelp(f)...)
}
