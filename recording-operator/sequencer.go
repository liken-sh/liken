package main

// The Sequencers of midi-operator, as far as the page, the access of its keys, and
// the notes of a session need them. Each one is a program that plays an instrument on a MidiClock.

import (
	"cmp"
	"slices"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const sequencersGroup, sequencersVersion = "midi.liken.sh", "v1alpha1"

var sequencersResource = schema.GroupVersionResource{Group: sequencersGroup, Version: sequencersVersion, Resource: "sequencers"}

type sequencer struct {
	Metadata recording.Metadata `json:"metadata"`
	Spec     sequencerSpec      `json:"spec"`
	Status   struct {
		Node string `json:"node,omitempty"`
		// Port is the MidiPort with what it plays. It is there while the pod of the
		// Sequencer restarts, and when it's muted.
		Port       string                 `json:"port,omitempty"`
		Patterns   []sequencerPattern     `json:"patterns,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

type sequencerSpec struct {
	Clock string `json:"clock"`
	// Plays has either the name of a Synthesizer or a selector. A program that only
	// listens has neither.
	Plays struct {
		Synthesizer string `json:"synthesizer,omitempty"`
		Selector    string `json:"selector,omitempty"`
		Channel     int    `json:"channel"`
	} `json:"plays"`
	// Hears has the other ports that the program reads.
	Hears []struct{} `json:"hears,omitempty"`
	// Files is there for a program that plays somebody's files.
	Files *struct{} `json:"files,omitempty"`
	// Pattern is empty when the program plays its own default.
	Pattern string `json:"pattern,omitempty"`
	Muted   bool   `json:"muted,omitempty"`
}

// sequencerPattern is something that the program can play. One without a meter
// plays in every meter.
type sequencerPattern struct {
	Name  string `json:"name"`
	Style string `json:"style,omitempty"`
	Beats int    `json:"beats,omitempty"`
	Unit  int    `json:"unit,omitempty"`
}

// cables is how many virtual cables midi-operator gives the program: one for the clock and
// the notes, and one for each port that it hears.
func (s sequencer) cables() int64 { return 1 + int64(len(s.Spec.Hears)) }

// followersOf returns the Sequencers in a namespace that follow a MidiClock, by
// their names.
func followersOf(clock, namespace string, all []sequencer) []sequencer {
	found := slices.DeleteFunc(slices.Clone(all), func(s sequencer) bool {
		return s.Spec.Clock != clock || s.Metadata.Namespace != namespace || s.Metadata.DeletionTimestamp != nil
	})
	slices.SortFunc(found, func(a, b sequencer) int { return cmp.Compare(a.Metadata.Name, b.Metadata.Name) })
	return found
}
