package main

// The Synthesizer kind of midi-operator, which is still being designed.
// Everything that this operator knows of the kind is in this file.

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// conditionPortsFound is False on a Synthesizer when one of the jacks that
// its spec declares has no MidiPort.
const conditionPortsFound = "PortsFound"

var synthesizersResource = schema.GroupVersionResource{Group: midiDriver, Version: "v1alpha1", Resource: "synthesizers"}

// synthesizer is an instrument that midi-operator reads settings from.
// Its status names the MidiPorts that it receives and sends on, each one
// also while the other is unplugged. MidiOut is nil for one that sends
// nothing.
type synthesizer struct {
	Metadata midiMetadata `json:"metadata"`
	Spec     struct {
		MidiOut *struct{} `json:"midiOut,omitempty"`
	} `json:"spec,omitzero"`
	Status struct {
		Ports struct {
			In  string `json:"in,omitempty"`
			Out string `json:"out,omitempty"`
		} `json:"ports,omitzero"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitzero"`
}

// searched reports whether midi-operator looked for the ports of the
// current spec.
func (s synthesizer) searched() bool {
	found, exists := conditions.Find(s.Status.Conditions, conditionPortsFound)
	return exists && found.ObservedGeneration == s.Metadata.Generation
}

func synthesizerMark(s synthesizer) string {
	return fmt.Sprintf("%s %q %q %v %v", s.Metadata.UID, s.Status.Ports.In, s.Status.Ports.Out, s.Spec.MidiOut != nil, s.searched())
}

type synthesizers struct {
	// kindMissing is true when the cluster has no Synthesizer kind.
	kindMissing bool
	items       []synthesizer
}

// jack is MIDI IN or MIDI OUT of a Synthesizer. It has either the name of
// its MidiPort or a problem.
type jack struct {
	name    string
	role    studio.PortRole
	port    string
	problem *problem
}

// jacks returns MIDI IN of a Synthesizer, and MIDI OUT when it has one.
// Either cable can be unplugged alone, so each jack has its own problem.
func (s synthesizers) jacks(name string) ([]jack, *problem) {
	if s.kindMissing {
		return nil, failed(reasonSynthesizerKindMissing,
			"The cluster has no Synthesizer kind (%s), so upgrade midi-operator, or select the instrument with port", synthesizersResource.GroupResource())
	}
	at := slices.IndexFunc(s.items, func(item synthesizer) bool { return item.Metadata.Name == name })
	if at < 0 {
		return nil, failed(reasonSynthesizerNotFound, "The Synthesizer %q doesn't exist", name)
	}
	item := s.items[at]
	found := func(short string, role studio.PortRole, label, port string) jack {
		next := jack{name: short, role: role, port: port}
		switch {
		case port != "":
		case !item.searched():
			next.problem = failed(reasonSynthesizerPortsUnknown, "The Synthesizer %q hasn't reported the MidiPort of its %s", name, label)
		default:
			next.problem = failed(reasonMidiPortNotFound, "The Synthesizer %q has no MidiPort for its %s, and its %s condition says why", name, label, conditionPortsFound)
		}
		return next
	}
	jacks := []jack{found("in", studio.RoleIn, "MIDI IN", item.Status.Ports.In)}
	if item.Spec.MidiOut != nil || item.Status.Ports.Out != "" {
		jacks = append(jacks, found("out", studio.RoleOut, "MIDI OUT", item.Status.Ports.Out))
	}
	return jacks, nil
}
