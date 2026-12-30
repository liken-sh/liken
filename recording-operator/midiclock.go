package main

// The MidiClock kind of midi-operator, with only the fields that this program
// reads, as in synthesizer.go.

import (
	"fmt"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
)

type midiClock struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid,omitempty"`
	} `json:"metadata"`
	Spec struct {
		// Internal makes midi-operator send the clock itself.
		Internal *struct {
			Running bool `json:"running,omitempty"`
		} `json:"internal,omitempty"`
	} `json:"spec"`
	Status struct {
		Node       string                 `json:"node,omitempty"`
		Running    bool                   `json:"running,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitzero"`
}

// midiClockMark is what of a MidiClock can change what a pass does. Its tempo
// can't.
func midiClockMark(m midiClock) string {
	ready, _ := conditions.Find(m.Status.Conditions, conditionReady)
	return fmt.Sprint(m.Metadata.UID, m.sentByItself(), m.Status.Node, m.Status.Running, ready.Status, ready.Message)
}

func (m *midiClock) sentByItself() bool { return m.Spec.Internal != nil && m.Spec.Internal.Running }

// midiClockNamed returns a MidiClock, or why there is none.
func (o *operator) midiClockNamed(name string) (*midiClock, *missing) {
	view := o.watched.midiClocks.View()
	switch {
	case view.Absent:
		return nil, &missing{waiting: waiting{reasonMidiClockKindMissing, "The cluster has no MidiClock kind. Install midi-operator"}}
	case !o.watched.midiClocks.Synced() && o.watched.refusedClocks.Load():
		return nil, &missing{waiting: waiting{reasonAccessMissing, "The operator may not read MidiClocks, so nobody can start one. Apply the operator's manifests of this release"}}
	case !o.watched.midiClocks.Synced():
		return nil, &missing{waiting{reasonConductorStarting, "The API server hasn't answered about the MidiClocks yet"}, true}
	}
	for _, each := range informer.CachedList[midiClock](view) {
		if each.Metadata.Name == name {
			return &each, nil
		}
	}
	return nil, &missing{waiting: waiting{reasonMidiClockNotFound, fmt.Sprintf("The cluster has no MidiClock named %s", name)}}
}
