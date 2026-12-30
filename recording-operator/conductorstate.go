package main

// What the conductor says. `recorder conduct` says it to follow-clock
// (recorder/CONDUCTOR.md), and follow-clock says it to the operator, with its own
// reason when it refused a start.

import (
	"encoding/json"
	"fmt"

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
	recording.Tempo
	Bar *conductorBar `json:"bar,omitempty"`
}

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
	return s.State != next.State || *s.status() != *next.status()
}
