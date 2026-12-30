package main

// Where the bar of the clock is. The conductor says each bar as it begins, and the
// page counts the beats from there with the tempo. The line comes through a
// network and the page is drawn a moment later, so a beat is about right for
// somebody who looks for their place, and no more.

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// What the conductor says that the clock does (recorder/CONDUCTOR.md).
const (
	clockStopped  = "stopped"
	clockStarting = "starting"
	clockRunning  = "running"
	clockStopping = "stopping"

	// clockConnecting is what the program beside the conductor says while it has no
	// connection to it. Nobody knows then what the clock does.
	clockConnecting = "connecting"
)

// clockLine is one line of the conductor's GET /state.
type clockLine struct {
	State string `json:"state"`
	// Run is the startAt of the last start.
	Run     string `json:"run,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	recording.Tempo
	Bar *clockBar `json:"bar,omitempty"`
}

// clockBar is the bar that plays. 0 is the count-in.
type clockBar struct {
	Number int `json:"number"`
}

func readClockLine(line []byte) (clockLine, error) {
	var state clockLine
	err := json.Unmarshal(line, &state)
	if err == nil && state.State == "" {
		err = fmt.Errorf("the line %q has no state", line)
	}
	return state, err
}

// lateBar is the part of a beat for which the last beat of a bar stays when the
// next bar isn't there yet. After that, nobody knows where the beat is.
const lateBar = .5

// conductorHearing is what the lines of one connection say together.
type conductorHearing struct {
	// state is empty without a connection.
	state           string
	run             string
	reason, message string
	tempo           recording.Tempo
	// bar is -1 while nobody knows it.
	bar int
	// beats is how much of the bar was over at the time beatsAt, in beats. beatsAt
	// is zero while nobody knows, because the first line of a connection can come
	// in the middle of a bar.
	beats   float64
	beatsAt time.Time
	// lostAt is when a clock that goes was heard last, and zero while somebody hears
	// it.
	lostAt time.Time
	// deaf means that the program beside the conductor has no connection to it, so it
	// can't pass on a stop yet.
	deaf bool
	// endsAt is the end of the last bar of a clock that nobody hears.
	endsAt time.Time
}

// goesUnheard is how long a clock that ran counts as one that runs when nobody hears
// it any more. Its conductor goes on without the program beside it and without a
// network. A conductor that starts again takes some seconds, and says what it does
// then.
const goesUnheard = 15 * time.Second

// lose takes the end of the connection.
func (h *conductorHearing) lose(now time.Time) {
	if h.state != clockStarting && h.state != clockRunning {
		*h = conductorHearing{}
		return
	}
	if h.lostAt.IsZero() {
		h.lostAt = now
	}
	h.bar, h.beatsAt = -1, time.Time{}
}

// at returns what somebody knows about the clock now.
func (h conductorHearing) at(now time.Time) conductorHearing {
	if !h.lostAt.IsZero() && now.Sub(h.lostAt) >= goesUnheard {
		return conductorHearing{}
	}
	return h
}

// unwanted returns what an unheard clock does whose start is gone since a time. The
// program beside the conductor reads the Recorder without us, so the clock plays the bar
// to its end and stops.
func (h conductorHearing) unwanted(since, now time.Time) conductorHearing {
	if h.lostAt.IsZero() || h.deaf || since.IsZero() {
		return h
	}
	ends := since.Add(lengthOfBar(h.tempo))
	if !now.Before(ends) {
		return conductorHearing{state: clockStopped, run: h.run, bar: -1}
	}
	h.state, h.lostAt, h.endsAt = clockStopping, time.Time{}, ends
	return h
}

func (h *conductorHearing) hear(line clockLine, now time.Time) {
	if line.State == clockConnecting {
		h.lose(now)
		h.deaf = !h.lostAt.IsZero()
		return
	}
	next := conductorHearing{state: line.State, run: line.Run, reason: line.Reason, message: line.Message, tempo: line.Tempo, bar: -1}
	if line.Bar != nil && next.goes() {
		next.bar = line.Bar.Number
		switch {
		case h.state == "" || !h.lostAt.IsZero():
		case h.run != next.run || h.bar != next.bar:
			next.beatsAt = now
		case !h.beatsAt.IsZero():
			next.beats, next.beatsAt = h.over(now), now
		}
	}
	*h = next
}

// goes reports whether the clock runs, or will in a moment.
func (h conductorHearing) goes() bool {
	return h.state == clockStarting || h.state == clockRunning || h.state == clockStopping
}

// over returns how much of the bar is over, in beats.
func (h conductorHearing) over(now time.Time) float64 {
	return h.beats + max(0, now.Sub(h.beatsAt).Seconds())*h.tempo.BeatsPerMinute/60
}

// beat returns the beat that plays, from 1, and 0 while nobody knows it.
func (h conductorHearing) beat(now time.Time) int {
	if h.beatsAt.IsZero() || h.tempo.BeatsPerMinute <= 0 || h.tempo.Beats <= 0 {
		return 0
	}
	over := h.over(now)
	if over >= float64(h.tempo.Beats)+lateBar {
		return 0
	}
	return min(int(math.Floor(over)), h.tempo.Beats-1) + 1
}

// nextBeat returns the time until beat or at has another result, and false when only
// a line changes them.
func (h conductorHearing) nextBeat(now time.Time) (time.Duration, bool) {
	if !h.lostAt.IsZero() {
		return max(h.lostAt.Add(goesUnheard).Sub(now), time.Millisecond), true
	}
	if !h.endsAt.IsZero() {
		return max(h.endsAt.Sub(now), time.Millisecond), true
	}
	beat := h.beat(now)
	if beat == 0 {
		return 0, false
	}
	next := float64(beat)
	if beat == h.tempo.Beats {
		next += lateBar
	}
	left := (next - h.over(now)) * 60 / h.tempo.BeatsPerMinute
	return max(time.Duration(math.Ceil(left*1000))*time.Millisecond, time.Millisecond), true
}
