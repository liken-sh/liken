package studio

import (
	"cmp"
	"fmt"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// ConditionInstrumentsReady is the condition of a Studio that has
// instruments. It is separate from ConditionReady, because an unplugged
// keyboard must not stop a recording of the audio.
const ConditionInstrumentsReady = "InstrumentsReady"

// DefaultPortClass is the DeviceClass of a MIDI port when an instrument
// names none. The guides of midi-operator create it.
const DefaultPortClass = "midi-port"

// Instrument joins the notes of an instrument to its sound. It has
// either Synthesizer or Port. The CRD's CEL rule enforces that.
type Instrument struct {
	Name string `json:"name"`

	// Synthesizer names a Synthesizer of midi-operator, whose status has
	// its MidiPorts. Port selects the MidiPort that plays an instrument
	// with no Synthesizer.
	Synthesizer string        `json:"synthesizer,omitempty"`
	Port        *PortSelector `json:"port,omitempty"`

	PlayedFrom []PlayedFrom `json:"playedFrom,omitempty"`

	// Returns names the channels and groups of the Studio that carry the
	// instrument's sound.
	Returns []string `json:"returns,omitempty"`
}

// PortSelector selects one MidiPort the way a request of a ResourceClaim
// does.
type PortSelector struct {
	Class    string `json:"class,omitempty"`
	Selector string `json:"selector"`
}

// ClassName returns the DeviceClass of the selector. The CRD fills in
// the default, and an object from before that has none.
func (p PortSelector) ClassName() string { return cmp.Or(p.Class, DefaultPortClass) }

// PlayedFrom is a port whose notes play the instrument, such as a
// keyboard's.
type PlayedFrom struct {
	Name         string `json:"name"`
	PortSelector `json:",inline"`
}

// InstrumentStatus is what the operator found for one entry of
// spec.instruments.
type InstrumentStatus struct {
	Name        string `json:"name"`
	Synthesizer string `json:"synthesizer,omitempty"`

	// Ports has the ports of playedFrom, in the order of the spec, and
	// then the instrument's own.
	Ports []InstrumentPort `json:"ports,omitempty"`

	// Returns has each channel once, in the order of spec.sources.
	Returns []InstrumentReturn `json:"returns,omitempty"`
}

// PortRole is what a port is to its instrument.
type PortRole string

const (
	// RolePlayedFrom is a port whose notes play the instrument.
	RolePlayedFrom PortRole = "PlayedFrom"
	// RoleIn is the port that the instrument receives notes on.
	RoleIn PortRole = "In"
	// RoleOut is the port that a synthesizer sends its own notes and the
	// changes of its front panel on.
	RoleOut PortRole = "Out"
)

// InstrumentPort is one MidiPort of an instrument. Name is unique within
// the instrument: the name from playedFrom, or in or out.
type InstrumentPort struct {
	Name string   `json:"name"`
	Role PortRole `json:"role"`

	// Class and Selector are the ones that the operator evaluated, so a
	// ResourceClaim made from them requests the same port. The selector
	// has the direction of the port, which the one in the spec needn't
	// have.
	Class    string `json:"class,omitempty"`
	Selector string `json:"selector,omitempty"`

	// MidiPort and Node are empty until the port is found. A claim for a
	// port that isn't there keeps its pod Pending.
	MidiPort string `json:"midiPort,omitempty"`
	Node     string `json:"node,omitempty"`

	// Connected says whether a MidiConnection carries the notes of a
	// PlayedFrom port to the instrument's In port. It is nil for the
	// other roles, and while the operator can't read the MidiConnections.
	Connected *bool `json:"connected,omitempty"`
}

// InstrumentReturn is one channel that carries the instrument's sound.
// Source is the name of the channel's entry of spec.sources.
type InstrumentReturn struct {
	Channel string `json:"channel"`
	Source  string `json:"source"`
	Number  int    `json:"number"`
}

// NotePorts returns the ports to claim for a recording of the
// instrument's notes: each PlayedFrom port and the Out port, when it is
// there.
func (i InstrumentStatus) NotePorts() []InstrumentPort {
	var ports []InstrumentPort
	for _, port := range i.Ports {
		if port.Role != RoleIn && port.MidiPort != "" {
			ports = append(ports, port)
		}
	}
	return ports
}

// Returns returns the channels of an instrument's returns, each once and
// in the order of the wiring. The error is an *UnknownNameError for a
// name that the Studio doesn't have.
func (w *Wiring) Returns(instrument Instrument) ([]InstrumentReturn, error) {
	if len(instrument.Returns) == 0 {
		return nil, nil
	}
	selected := map[string]bool{}
	for _, name := range instrument.Returns {
		channels, known := w.members[name]
		if !known {
			return nil, &UnknownNameError{List: "returns", Name: name}
		}
		for channel := range channels {
			selected[channel] = true
		}
	}
	var returns []InstrumentReturn
	for _, channel := range w.ordered(selected) {
		returns = append(returns, InstrumentReturn{Channel: channel.Name, Source: channel.Source, Number: channel.Number})
	}
	return returns, nil
}

// CurrentInstruments returns the instruments of the status, when the
// operator has seen the current spec. It returns them also while
// InstrumentsReady is False, because one missing port leaves the others
// usable. A port that wasn't found has no MidiPort. The error is a
// *NotReadyError.
func (s *Studio) CurrentInstruments() ([]InstrumentStatus, error) {
	if len(s.Spec.Instruments) == 0 {
		return nil, nil
	}
	if err := s.seen(ConditionInstrumentsReady); err != nil {
		return nil, err
	}
	return s.Status.Instruments, nil
}

// seen returns a *NotReadyError when the operator hasn't written this
// condition for the current spec, so the status beside it is of another
// one.
func (s *Studio) seen(kind string) error {
	held, found := conditions.Find(s.Status.Conditions, kind)
	switch {
	case !found:
		return &NotReadyError{Studio: s.Metadata.Name, Message: fmt.Sprintf("studio-operator hasn't written its %s condition yet", kind)}
	case held.ObservedGeneration != s.Metadata.Generation:
		return &NotReadyError{Studio: s.Metadata.Name, Message: fmt.Sprintf(
			"its %s condition is for generation %d, and the spec is at generation %d", kind, held.ObservedGeneration, s.Metadata.Generation)}
	}
	return nil
}
