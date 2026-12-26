package main

// The MidiPort and MidiConnection kinds of midi-operator, with only the
// fields that this operator reads. midi-operator's own types are in its
// main package, which no other program can import.

import (
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// midiDriver is the DRA driver whose devices are the MidiPorts. It is
	// also the API group, and the domain of the attributes.
	midiDriver = "midi.liken.sh"

	// disconnectedTaint is on the device of an unplugged port that a
	// claim still holds.
	disconnectedTaint = midiDriver + "/disconnected"

	conditionConnected = "Connected"
)

var (
	portsResource       = schema.GroupVersionResource{Group: midiDriver, Version: "v1alpha1", Resource: "midiports"}
	connectionsResource = schema.GroupVersionResource{Group: midiDriver, Version: "v1alpha1", Resource: "midiconnections"}
)

type midiMetadata struct {
	Name       string `json:"name"`
	UID        string `json:"uid,omitempty"`
	Generation int64  `json:"generation,omitempty"`
}

type midiPort struct {
	Metadata midiMetadata `json:"metadata"`
	Status   struct {
		Node string `json:"node"`
	} `json:"status,omitzero"`
}

// midiConnection carries the notes of one MidiPort to another. Its status
// names the ports that its selectors matched.
type midiConnection struct {
	Metadata midiMetadata `json:"metadata"`
	Status   struct {
		From       string                 `json:"from,omitempty"`
		To         string                 `json:"to,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitzero"`
}

func (c midiConnection) connected() bool {
	held, _ := conditions.Find(c.Status.Conditions, conditionConnected)
	return held.Status == conditions.True
}

// midiView is what a pass knows of the MIDI in the cluster.
type midiView struct {
	// unread has the plural of each MIDI kind whose store isn't complete,
	// because its first read hasn't finished or the API server forbids
	// it.
	unread []string
	// kindMissing is true when the cluster has no MidiPort kind.
	kindMissing  bool
	ports        []midiPort
	connections  []midiConnection
	synthesizers synthesizers
}

// portOf returns the MidiPort that a device is. The device has the name
// of the MidiPort without the machine's name, as the manual of
// midi-operator says.
func (v midiView) portOf(d device) (midiPort, bool) {
	node := d.text("node")
	for _, port := range v.ports {
		if port.Status.Node == node && strings.HasSuffix(port.Metadata.Name, "-"+d.Name) {
			return port, true
		}
	}
	return midiPort{}, false
}

// joined reports whether a MidiConnection carries the notes of one port
// to the other.
func (v midiView) joined(from, to string) bool {
	for _, connection := range v.connections {
		if from != "" && connection.Status.From == from && connection.Status.To == to && connection.connected() {
			return true
		}
	}
	return false
}

// The direction of a port, as the machine sees it: a keyboard is a
// Source.
const (
	midiSource      = "Source"
	midiDestination = "Destination"
)

// directed returns the selector for a claim of a port in one direction. A
// keyboard often has a port in each direction, and the scheduler takes
// either one, so the operator adds the direction to what a person wrote.
// The parenthesis is on a line of its own because the selector can end
// with a comment.
func directed(want studio.PortSelector, direction string) studio.SourceSelector {
	return studio.SourceSelector{
		Class:    want.ClassName(),
		Selector: `device.attributes["midi.liken.sh"].direction == "` + direction + `" && (` + strings.TrimSpace(want.Selector) + "\n)",
	}
}
