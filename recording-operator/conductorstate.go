package main

// What the conductor says. `recorder conduct` says it to follow-clock
// (recorder/CONDUCTOR.md), and follow-clock says it to the operator, with its own
// reason when it refused a start.

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	conductorStopped  = "stopped"
	conductorStarting = "starting"
	conductorRunning  = "running"
	conductorStopping = "stopping"

	// conductorConnecting comes only from follow-clock, while it doesn't know the
	// Recorder or the conductor yet. The message says which.
	conductorConnecting = "connecting"
)

type conductorState struct {
	State string `json:"state"`
	// Run is the startAt of the last start.
	Run     string `json:"run,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Loop means that it has a chord loop.
	Loop bool `json:"loop,omitempty"`
	recording.Tempo
	Bar *conductorBar `json:"bar,omitempty"`
	// Changes has the newest one last. sessiontempo.go makes the tempo of a
	// session from them.
	Changes []conductorChange `json:"changes,omitempty"`
}

// conductorChange is a start, a beat from which on the tempo, the meter, or the
// clock of the Sink was another one, or the end of a run.
type conductorChange struct {
	Run         string `json:"run"`
	Bar         int    `json:"bar"`
	Beat        int    `json:"beat"`
	Position    uint64 `json:"position"`
	Nanoseconds uint64 `json:"nanoseconds"`
	SampleRate  int64  `json:"sampleRate"`
	// NewClock means that Position has nothing to do with the ones before it.
	NewClock bool `json:"newClock,omitempty"`
	// End is for the end of a run. That entry has only Run, Position, and
	// Nanoseconds besides.
	End bool `json:"end,omitempty"`
	recording.Tempo
}

// mostChangesTold is how many changes follow-clock tells the operator, which reads
// each one as it comes. A line there has at most maxLine bytes, and the 1,000 of the
// conductor don't fit.
const mostChangesTold = 200

// conductorBar is the bar that plays, or the last one. 0 is the count-in.
type conductorBar struct {
	Number int `json:"number"`
	// Position is the frame of its first tick on the clock of the Sink, and
	// Nanoseconds the same moment on the machine's CLOCK_MONOTONIC.
	Position    uint64 `json:"position"`
	Nanoseconds uint64 `json:"nanoseconds"`
}

func readConductorState(line []byte) (conductorState, error) {
	var state conductorState
	err := json.Unmarshal(line, &state)
	if err == nil && state.State == "" {
		err = fmt.Errorf("the line %q has no state", line)
	}
	return state, err
}

// runs reports whether ticks go out.
func (s conductorState) runs() bool {
	return s.State == conductorRunning || s.State == conductorStopping
}

// isBusy reports whether a start would do nothing.
func (s conductorState) isBusy() bool { return s.runs() || s.State == conductorStarting }

// status returns what the operator writes about it. That has no bar, because a
// bar passes every few seconds.
func (s conductorState) status() *recording.ClockStatus {
	status := &recording.ClockStatus{Running: s.runs(), StartAt: s.Run, Reason: s.Reason, Message: s.Message}
	if status.Running {
		status.Tempo = s.Tempo
	}
	return status
}

func (s conductorState) differs(next conductorState) bool {
	return s.State != next.State || *s.status() != *next.status() || !slices.Equal(s.Changes, next.Changes)
}
