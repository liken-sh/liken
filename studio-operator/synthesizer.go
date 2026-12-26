package main

// The Synthesizer kind of midi-operator, which is still being designed.
// Everything that this operator knows of the kind is in this file.

import (
	"fmt"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

var synthesizersResource = schema.GroupVersionResource{Group: midiDriver, Version: "v1alpha1", Resource: "synthesizers"}

// synthesizer is an instrument that midi-operator reads settings from.
// Its status names the MidiPorts that it receives and sends on. One that
// sends nothing has no Out.
type synthesizer struct {
	Metadata midiMetadata `json:"metadata"`
	Status   struct {
		Ports struct {
			In  string `json:"in,omitempty"`
			Out string `json:"out,omitempty"`
		} `json:"ports,omitzero"`
	} `json:"status,omitzero"`
}

func synthesizerMark(s synthesizer) string {
	return fmt.Sprintf("%s %q %q", s.Metadata.UID, s.Status.Ports.In, s.Status.Ports.Out)
}

type synthesizers struct {
	// kindMissing is true when the cluster has no Synthesizer kind.
	kindMissing bool
	items       []synthesizer
}

// ports returns the names of the MidiPorts of a Synthesizer. out is empty
// for one that has none.
func (s synthesizers) ports(name string) (in, out string, trouble *problem) {
	if s.kindMissing {
		return "", "", failed(reasonSynthesizerKindMissing,
			"The cluster has no Synthesizer kind (%s), so upgrade midi-operator, or select the instrument with port", synthesizersResource.GroupResource())
	}
	for _, item := range s.items {
		if item.Metadata.Name != name {
			continue
		}
		if item.Status.Ports.In == "" {
			return "", "", failed(reasonSynthesizerPortsUnknown, "The Synthesizer %q hasn't reported the MidiPort that plays it", name)
		}
		return item.Status.Ports.In, item.Status.Ports.Out, nil
	}
	return "", "", failed(reasonSynthesizerNotFound, "The Synthesizer %q doesn't exist", name)
}
