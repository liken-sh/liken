package studio

import (
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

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

	// Commands is what a screen or a person asked for. The operator never
	// writes it, and its own writes of the status keep it. Results is what
	// became of it.
	Commands *MixerCommands `json:"commands,omitempty"`
	Results  *MixerResults  `json:"results,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// AuxInputKey is the key of the aux input in a map by input. Every other key
// is the number of an input.
const AuxInputKey = "aux"

// MixerCommands has the only changes that the operator makes at a mixer. Mute
// is by input, so two quick presses on two inputs don't replace each other.
type MixerCommands struct {
	Mute map[string]MuteCommand `json:"mute,omitempty"`
}

// MuteCommand mutes one input, or ends its mute.
type MuteCommand struct {
	// ID is a value that no other command has.
	ID string    `json:"id"`
	At time.Time `json:"at"`

	// Muted is the state that somebody wants, and not a change of it.
	Muted bool `json:"muted"`
}

// CommandLifetime is how old a command can be when the operator sends it.
const CommandLifetime = 5 * time.Second

// MixerResults has the same keys as MixerCommands.
type MixerResults struct {
	Mute map[string]CommandResult `json:"mute,omitempty"`
}

// CommandResult is what became of the command with the same ID.
type CommandResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`

	// Reason is empty after ResultConfirmed.
	Reason string `json:"reason,omitempty"`
}

const (
	// ResultConfirmed means that the mixer reported the new state.
	ResultConfirmed = "Confirmed"
	ResultFailed    = "Failed"
)

// The reasons of a ResultFailed.
const (
	ReasonExpired      = "Expired"
	ReasonUnreachable  = "Unreachable"
	ReasonNotConfirmed = "NotConfirmed"
	ReasonUnknownInput = "UnknownInput"
)

// MixerInput is an input of the mixer. Name is empty when nobody has
// named the input on the mixer.
type MixerInput struct {
	Number int    `json:"number"`
	Name   string `json:"name,omitempty"`

	// Muted is nil when the mixer hasn't reported it.
	Muted *bool `json:"muted,omitempty"`

	// FaderDecibels is a decimal number, or -inf for a fader that is all
	// the way down. It is empty unless the audio interface takes the
	// input after its fader.
	FaderDecibels string `json:"faderDecibels,omitempty"`

	// Preamp is nil for an input that takes its signal from somewhere
	// else.
	Preamp *Preamp `json:"preamp,omitempty"`

	// FromUSB is the USB channel that the input takes its sound from, and
	// is zero while the input listens to its jack.
	FromUSB int `json:"fromUSB,omitempty"`
}

// Preamp is the microphone preamp that an input takes its signal from.
// Its number is also the number of the jack, and it can differ from the
// input's.
type Preamp struct {
	Number int `json:"number"`

	// GainDecibels is a decimal number, and is empty when the mixer
	// hasn't reported it.
	GainDecibels string `json:"gainDecibels,omitempty"`

	// PhantomPower is nil when the mixer hasn't reported it.
	PhantomPower *bool `json:"phantomPower,omitempty"`
}

// BehringerStatus is what only a Behringer mixer reports.
type BehringerStatus struct {
	// USB is the routing of the mixer's USB interface, by channel.
	USB []USBChannel `json:"usb,omitempty"`

	// Aux is the stereo aux input, whose two sides have the signals AuxL
	// and AuxR.
	Aux *AuxInput `json:"aux,omitempty"`
}

// AuxInput is the aux input of a Behringer mixer. Muted is nil when the
// mixer hasn't reported it.
type AuxInput struct {
	Name  string `json:"name,omitempty"`
	Muted *bool  `json:"muted,omitempty"`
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
	usb, found := s.usbChannel(number)
	if !found {
		return Capture{}
	}
	name := s.inputName(usb.Input)
	if aux := s.aux(usb); aux != nil {
		name = aux.Name
	}
	return Capture{Signal: usb.Signal, MixerName: name, Tap: usb.Tap}
}

// Muted reports whether the mixer mutes the input whose signal is on one
// channel of its audio interface. It is nil for a signal that isn't an
// input, and until the mixer has reported the mute.
func (s MixerStatus) Muted(number int) *bool {
	usb, found := s.usbChannel(number)
	if !found {
		return nil
	}
	if aux := s.aux(usb); aux != nil {
		return aux.Muted
	}
	for _, input := range s.Inputs {
		if input.Number == usb.Input {
			return input.Muted
		}
	}
	return nil
}

// InputsFrom returns the inputs that take their sound from a USB channel, which
// is how people hear what a computer plays.
func (s MixerStatus) InputsFrom(channel int) []MixerInput {
	var inputs []MixerInput
	for _, input := range s.Inputs {
		if input.FromUSB == channel {
			inputs = append(inputs, input)
		}
	}
	return inputs
}

func (s MixerStatus) usbChannel(number int) (USBChannel, bool) {
	if s.Behringer == nil {
		return USBChannel{}, false
	}
	for _, usb := range s.Behringer.USB {
		if usb.Channel == number {
			return usb, true
		}
	}
	return USBChannel{}, false
}

// aux returns the aux input when a side of it is the signal of a USB
// channel, and nil otherwise.
func (s MixerStatus) aux(usb USBChannel) *AuxInput {
	if usb.Signal != "AuxL" && usb.Signal != "AuxR" {
		return nil
	}
	return s.Behringer.Aux
}

// FollowsFader reports whether the mixer takes the signal after its
// fader, so that a fader that moves changes a recording. A tap is in the
// notation of the X Air series, the only one that a driver reports.
func (c Capture) FollowsFader() bool { return c.Tap == "POST" }

// FollowsMute reports whether a mute on the mixer silences the signal.
// +M is a tap whose signal the mute also applies to.
func (c Capture) FollowsMute() bool { return c.FollowsFader() || strings.HasSuffix(c.Tap, "+M") }

func (s MixerStatus) inputName(number int) string {
	for _, input := range s.Inputs {
		if input.Number == number {
			return input.Name
		}
	}
	return ""
}
