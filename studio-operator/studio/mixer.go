package studio

import "github.com/liken-sh/liken/kubernetes/conditions"

// Mixer is a mixer that the operator reads over the network, and whose
// audio reaches a machine as a Source.
type Mixer struct {
	APIVersion string      `json:"apiVersion,omitempty"`
	Kind       string      `json:"kind,omitempty"`
	Metadata   Metadata    `json:"metadata"`
	Spec       MixerSpec   `json:"spec"`
	Status     MixerStatus `json:"status,omitzero"`
}

func (m *Mixer) GetObjectMeta() objectMeta { return &m.Metadata }

// MixerSpec has one driver block, which says how to reach the mixer. The
// CRD's CEL rule enforces that there is exactly one.
type MixerSpec struct {
	Source    SourceSelector `json:"source"`
	Behringer *Behringer     `json:"behringer,omitempty"`
}

// Address returns the address in the driver block, and an empty string
// when the spec has no block that this package knows.
func (s MixerSpec) Address() string {
	if s.Behringer != nil {
		return s.Behringer.Address
	}
	return ""
}

// Behringer reaches a mixer of Behringer's X Air series.
type Behringer struct {
	// Address is a host name or an IP address, with an optional UDP
	// port.
	Address string `json:"address"`
}

// MixerStatus is what the operator read from a mixer, and the Source
// that spec.source selected.
type MixerStatus struct {
	// Address is the spec's address that the readings below came from.
	// The operator keeps the readings while the mixer is off, and drops
	// them when the spec names another address.
	Address  string       `json:"address,omitempty"`
	Model    string       `json:"model,omitempty"`
	Firmware string       `json:"firmware,omitempty"`
	Inputs   []MixerInput `json:"inputs,omitempty"`

	Source SelectedSource `json:"source,omitzero"`

	Behringer *BehringerStatus `json:"behringer,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// MixerInput is an input of the mixer. Name is empty when nobody has
// named the input on the mixer.
type MixerInput struct {
	Number int    `json:"number"`
	Name   string `json:"name,omitempty"`
}

// BehringerStatus is what only a Behringer mixer reports.
type BehringerStatus struct {
	// USB is the routing of the mixer's USB interface, by channel.
	USB []USBChannel `json:"usb,omitempty"`
}

// USBChannel is one channel that the mixer sends over USB. A field is
// empty when the mixer hasn't reported it.
type USBChannel struct {
	Channel int `json:"channel"`

	// Signal is the source of the channel, and Input is the number of
	// the mixer's input when the signal is one.
	Signal string `json:"signal,omitempty"`
	Input  int    `json:"input,omitempty"`

	Tap string `json:"tap,omitempty"`
}

// Capture returns what the mixer sends on one channel of its audio
// interface. It returns the zero Capture when the mixer hasn't reported
// the channel. Each driver has its own form of routing in the status,
// so a new driver adds a case here.
func (s MixerStatus) Capture(number int) Capture {
	if s.Behringer == nil {
		return Capture{}
	}
	for _, usb := range s.Behringer.USB {
		if usb.Channel == number {
			return Capture{Signal: usb.Signal, MixerName: s.inputName(usb.Input), Tap: usb.Tap}
		}
	}
	return Capture{}
}

func (s MixerStatus) inputName(number int) string {
	for _, input := range s.Inputs {
		if input.Number == number {
			return input.Name
		}
	}
	return ""
}
