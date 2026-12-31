package main

// The Go types of MidiClock, and the messages that a clock is made of.

import (
	"math/bits"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

const (
	clockKind  = "MidiClock"
	clocksPath = "/apis/" + apiVersion + "/midiclocks"
)

func clockPath(name string) string { return clocksPath + "/" + name }

type midiClock struct {
	APIVersion string          `json:"apiVersion,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Metadata   metadata        `json:"metadata"`
	Spec       midiClockSpec   `json:"spec"`
	Status     midiClockStatus `json:"status,omitzero"`
}

func (c *midiClock) GetObjectMeta() objectMeta { return &c.Metadata }

type midiClockSpec struct {
	NodeName string         `json:"nodeName,omitempty"`
	Internal *internalClock `json:"internal,omitempty"`
}

// internalClock is a beat that the operator's own program sends.
type internalClock struct {
	QuarterNotesPerMinute float64 `json:"quarterNotesPerMinute,omitempty"`
	meter
	Running bool `json:"running,omitempty"`
}

// meter is a time signature, such as 6/8.
type meter struct {
	Beats int `json:"beats,omitempty"`
	Unit  int `json:"unit,omitempty"`
}

// midiClockStatus has two writers. The matcher writes Node and the
// conditions, and the pod on Node writes what it hears.
type midiClockStatus struct {
	Node string `json:"node,omitempty"`

	Running               bool    `json:"running"`
	QuarterNotesPerMinute float64 `json:"quarterNotesPerMinute,omitempty"`
	meter
	Followers int `json:"followers"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

const (
	timingClock  = 0xf8
	clockStart   = 0xfa
	clockResume  = 0xfb
	clockStop    = 0xfc
	ticksPerNote = 24 // in each quarter note, by the MIDI specification
)

// nextMeter is the meter that programs play in from now on. While a clock of the operator's
// own stands, its status has the meter of the last run, and its spec the one of the next.
// Nobody knows the next one of a clock that another program sends.
func (c *midiClock) nextMeter() meter {
	if next := c.Spec.Internal; next != nil && !c.Status.Running {
		return next.meter
	}
	return c.Status.meter
}

// ticks is the length of a bar.
func (m meter) ticks() int {
	if m.Beats == 0 || m.Unit == 0 {
		m = meter{4, 4}
	}
	return max(m.Beats*4*ticksPerNote/m.Unit, 1)
}

// timeSignature and barMarker are messages of the Universal Real Time
// SysEx, and go to every device (7F). MIDI counts 8 thirty-seconds in a
// quarter note, and the metronome clicks once for each beat of the meter.
func timeSignature(m meter) []byte {
	return []byte{0xf0, 0x7f, 0x7f, 3, 2, 4, byte(m.Beats), byte(bits.TrailingZeros(uint(m.Unit))), byte(4 * ticksPerNote / m.Unit), 8, 0xf7}
}

// barMarker has the number of the bar that begins at the next tick, in 14
// bits with the low ones first. The last bar of a count-in has the number
// 0, and the ones before it are negative.
func barMarker(bar int) []byte {
	return []byte{0xf0, 0x7f, 0x7f, 3, 1, byte(bar & 0x7f), byte(bar >> 7 & 0x7f), 0xf7}
}

// readMeter returns the meter of a Time Signature. The one that takes
// effect at the next Bar Marker has the number 0x42.
func readMeter(message []byte) (meter, bool) {
	if len(message) < 9 || !isClockSysEx(message) || message[4]&^0x40 != 2 || message[6] == 0 || message[7] > 6 {
		return meter{}, false
	}
	return meter{int(message[6]), 1 << message[7]}, true
}

// readBar reports whether a message is a Bar Marker, and whether its
// number says that the bars run. The number -8192 says that they don't.
func readBar(message []byte) (marker, runs bool) {
	if len(message) != 8 || !isClockSysEx(message) || message[4] != 1 {
		return false, false
	}
	return true, message[5] != 0 || message[6] != 0x40
}

func isClockSysEx(message []byte) bool {
	return message[0] == 0xf0 && message[1] == 0x7f && message[3] == 3 && message[len(message)-1] == 0xf7
}
