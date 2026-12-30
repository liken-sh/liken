package main

// What a Sequencer hears beside its clock: the port of a keyboard, or of
// another Sequencer. Each entry of spec.hears is one more request in the
// claim of the program, and the driver gives it a cable of its own.
//
// The operator doesn't know what the notes are for. The name of an entry
// is between the person and the program.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// The requests that the claim of every Sequencer has. The CRD refuses both
// as the name of an entry.
const (
	clockRequest = "clock"
	outRequest   = "out"
)

// hears is an entry of spec.hears. Without a channel, it's for all of them.
type hears struct {
	Name     string `json:"name"`
	Selector string `json:"selector"`
	Channel  int    `json:"channel,omitempty"`
}

// heardPort says which MidiPort an entry chose.
type heardPort struct {
	Name string `json:"name"`
	Port string `json:"port"`
}

// heard finds the port of each entry, in the order of the spec.
func (s *studio) heard(ctx context.Context, item *sequencerObject, node string) ([]midiPort, *problem) {
	if len(item.Spec.Hears) == 0 {
		return nil, nil
	}
	// A program that heard its own notes would play to itself.
	others := *s.find
	others.ports = slices.DeleteFunc(slices.Clone(others.ports), func(port midiPort) bool { return port.Metadata.Name == item.port(node) })
	var ports []midiPort
	for _, entry := range item.Spec.Hears {
		held := ""
		for _, each := range item.Status.Hears {
			if each.Name == entry.Name {
				held = each.Port
			}
		}
		chosen := others.choose(ctx, "hears["+entry.Name+"]", source, connectionEnd{entry.Selector}, held)
		if chosen.problem != nil {
			return nil, chosen.problem
		}
		if other := chosen.port.Status.Node; other != node {
			return nil, &problem{reasonDifferentMachines, fmt.Sprintf(
				"The MidiClock %q is on the machine %s and the MidiPort %s in spec.hears[%s] is on %s, and both must be on one machine",
				item.Spec.Clock, node, chosen.port.Metadata.Name, entry.Name, other)}
		}
		ports = append(ports, *chosen.port)
	}
	return ports, nil
}

// heardPorts is what status.hears shows.
func (s *sequencerObject) heardPorts(ports []midiPort) []heardPort {
	var shown []heardPort
	for index, port := range ports {
		shown = append(shown, heardPort{Name: s.Spec.Hears[index].Name, Port: port.Metadata.Name})
	}
	return shown
}

// withHeard adds the entries to what the version of a claim comes from.
// Without entries it adds nothing, so a release that knows them replaces
// no program of an earlier one.
func (s *sequencerObject) withHeard(content []any, more ...any) []any {
	if len(s.Spec.Hears) == 0 {
		return content
	}
	return append(append(content, s.Spec.Hears), more...)
}

// heardChannels returns the variable of each entry that has a channel. The
// router connects ports and no channels, so the program obeys it.
func (s *sequencerObject) heardChannels() []corev1.EnvVar {
	var variables []corev1.EnvVar
	for _, entry := range s.Spec.Hears {
		if entry.Channel != 0 {
			variables = append(variables, corev1.EnvVar{Name: "MIDI_CHANNEL_" + strings.ToUpper(entry.Name), Value: strconv.Itoa(entry.Channel)})
		}
	}
	return variables
}

// cables is how many the claim needs. The clock and the notes share one.
func (s *sequencerObject) cables() int64 { return 1 + int64(len(s.Spec.Hears)) }

// hearing is the end of the message of a program that plays.
func hearing(ports []heardPort) string {
	var words []string
	for _, each := range ports {
		words = append(words, fmt.Sprintf("%s as %s", each.Port, each.Name))
	}
	if len(words) == 0 {
		return ""
	}
	return ". It hears " + strings.Join(words, ", ")
}
