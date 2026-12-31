package main

// The tuner that answers in a test. It sends the lines of tunerstate.go about what somebody plays
// in the room, as the program in recorder/ does: one each 50 ms while a channel has a pitch, one at
// once for another state, and otherwise one each second. It knows the pitch of a tone and computes
// nothing.

import (
	"encoding/json"
	"math"
	"net/http"
	"time"
)

const (
	// tunerNotices is about how long a tone sounds before it has a pitch, and tunerHolds
	// before somebody holds a note.
	tunerNotices = 100 * time.Millisecond
	tunerHolds   = time.Second / 2
)

// tunerTrouble is what is wrong with the tuner of a room.
type tunerTrouble struct {
	// starts keeps it from hearing anything yet, and fails is why it can't.
	starts bool
	fails  string
	// floods sends four lines in the time of one.
	floods bool
}

type fakePitches struct {
	wish tunerWish
	room *fakeAudio
}

func (p *fakePitches) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !asksForState(w, r) {
		return
	}
	p.room.change(func(f *fakeAudio) { f.readers++; f.joined++ })
	defer p.room.change(func(f *fakeAudio) { f.readers-- })
	var before tunerState
	sent, began := time.Time{}, time.Now()
	for {
		state, pace := p.state(time.Now(), time.Since(began) < time.Second/linesPerSecond)
		if len(before.Channels) == 0 || state.State != before.State || state.Message != before.Message || hasPitch(state) || hasPitch(before) || time.Since(sent) >= time.Second {
			line, _ := json.Marshal(state)
			if _, err := w.Write(append(line, '\n')); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			sent = time.Now()
		}
		before = state
		select {
		case <-time.After(pace):
		case <-r.Context().Done():
			return
		}
	}
}

func hasPitch(s tunerState) bool {
	for _, each := range s.Channels {
		if each.Hertz > 0 {
			return true
		}
	}
	return false
}

// state returns what the tuner says now, and when it says the next thing.
func (p *fakePitches) state(now time.Time, joined bool) (tunerState, time.Duration) {
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	state, pace := tunerState{Source: p.wish.source, State: tunerListening}, time.Second/linesPerSecond
	if p.room.tuner.floods {
		pace /= 4
	}
	switch {
	case p.room.tuner.fails != "":
		state.State, state.Message = tunerFailed, p.room.tuner.fails
	case p.room.tuner.starts || joined:
		state.State = tunerStarting
	}
	for _, each := range p.wish.channels {
		input, played, since := tunedInput{tunerInput: each}, p.room.played[each.Number], now.Sub(p.room.since[each.Number])
		if state.State == tunerListening && played != nil && played.hertz > 0 && since >= tunerNotices {
			input.Hertz, input.Several = played.hertz, played.several
			if played.bend != nil {
				input.Hertz *= math.Pow(2, played.bend(since.Seconds())/1200)
			}
			state.Plays = state.Plays || since >= tunerHolds && played.level >= soundStarts
		}
		state.Channels = append(state.Channels, input)
	}
	return state, pace
}
