package main

import (
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/roland"
)

const (
	synthesizerKind  = "Synthesizer"
	synthesizersPath = "/apis/" + apiVersion + "/synthesizers"
)

func synthesizerPath(name string) string { return synthesizersPath + "/" + name }

type synthesizerObject struct {
	APIVersion string            `json:"apiVersion,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Metadata   metadata          `json:"metadata"`
	Spec       synthesizerSpec   `json:"spec"`
	Status     synthesizerStatus `json:"status,omitzero"`
}

func (s *synthesizerObject) GetObjectMeta() objectMeta { return &s.Metadata }

// The names on the instrument's rear panel. MIDI IN takes a Destination
// and MIDI OUT sends replies to a Source.
type synthesizerSpec struct {
	MidiIn  connectionEnd  `json:"midiIn"`
	MidiOut *connectionEnd `json:"midiOut,omitempty"`
	Roland  rolandSpec     `json:"roland"`
}

type rolandSpec struct {
	DeviceID int `json:"deviceID,omitempty"`
}

type synthPorts struct {
	In  string `json:"in,omitempty"`
	Out string `json:"out,omitempty"`
}

type synthesizerStatus struct {
	// The matcher assigns the pod on Node to these ports.
	Node  string     `json:"node,omitempty"`
	Ports synthPorts `json:"ports,omitzero"`

	// The pod reports the instrument that answered on those ports.
	Manufacturer string           `json:"manufacturer,omitempty"`
	Model        string           `json:"model,omitempty"`
	Mode         string           `json:"mode,omitempty"`
	Selection    *roland.Sound    `json:"selection,omitempty"`
	Parts        []roland.Part    `json:"parts,omitempty"`
	Roland       *roland.Settings `json:"roland,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
	Commands   synthCommands          `json:"commands,omitzero"`
	Results    synthResults           `json:"results,omitzero"`
}

type synthCommands struct {
	Select *selectCommand `json:"select,omitempty"`
}

type selectCommand struct {
	ID          string       `json:"id"`
	At          string       `json:"at"`
	Performance *soundChoice `json:"performance,omitempty"`
	Patch       *soundChoice `json:"patch,omitempty"`
	Part        int          `json:"part,omitempty"`
}

type soundChoice struct {
	Group  string `json:"group"`
	Number int    `json:"number"`
}

type synthResults struct {
	Select *selectResult `json:"select,omitempty"`
}

type selectResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}
