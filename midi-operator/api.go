package main

import "github.com/liken-sh/liken/kubernetes/conditions"

// The Go types of MidiPort and MidiConnection, and what every kind has.
// The CRDs in deploy/ have
// the full schemas, and the manual is made from their descriptions.

const (
	// domain is the API group, and also the domain of the attributes that
	// a selector reads.
	domain     = "midi.liken.sh"
	apiVersion = domain + "/v1alpha1"

	portKind       = "MidiPort"
	connectionKind = "MidiConnection"

	portsPath       = "/apis/" + apiVersion + "/midiports"
	connectionsPath = "/apis/" + apiVersion + "/midiconnections"
	nodesPath       = "/api/v1/nodes"
)

func portPath(name string) string       { return portsPath + "/" + name }
func connectionPath(name string) string { return connectionsPath + "/" + name }

type metadata struct {
	Name            string           `json:"name"`
	Namespace       string           `json:"namespace,omitempty"`
	UID             string           `json:"uid,omitempty"`
	Generation      int64            `json:"generation,omitempty"`
	ResourceVersion string           `json:"resourceVersion,omitempty"`
	OwnerReferences []ownerReference `json:"ownerReferences,omitempty"`

	Annotations map[string]string `json:"annotations,omitempty"`
}

// ownerReference makes Kubernetes delete an object with its owner. A
// MidiPort goes with its Node, because no pod is left on that machine to
// delete it.
type ownerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller,omitempty"`
}

// Only a Sequencer has a namespace.
func (m *metadata) GetNamespace() string       { return m.Namespace }
func (m *metadata) GetName() string            { return m.Name }
func (m *metadata) GetResourceVersion() string { return m.ResourceVersion }

type objectMeta = interface {
	GetNamespace() string
	GetName() string
	GetResourceVersion() string
}

// direction is which way the notes go, as the machine sees it.
type direction string

const (
	source      direction = "Source"
	destination direction = "Destination"
)

type midiPort struct {
	APIVersion string         `json:"apiVersion,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Metadata   metadata       `json:"metadata"`
	Status     midiPortStatus `json:"status,omitzero"`
}

func (p *midiPort) GetObjectMeta() objectMeta { return &p.Metadata }

// midiPortStatus is written only by the pod on the port's machine. An
// identity field that the device doesn't report is an empty string.
type midiPortStatus struct {
	Node       string    `json:"node"`
	Direction  direction `json:"direction"`
	Port       int       `json:"port"`
	PortName   string    `json:"portName"`
	DeviceName string    `json:"deviceName"`
	Vendor     string    `json:"vendor"`
	Product    string    `json:"product"`
	Serial     string    `json:"serial"`
	Location   string    `json:"location"`

	// Clock is set on the port of a MidiClock, and the next four fields on
	// the port of a Sequencer. Channel is the one that it plays on.
	Clock              string `json:"clock,omitempty"`
	Sequencer          string `json:"sequencer,omitempty"`
	SequencerNamespace string `json:"sequencerNamespace,omitempty"`
	Channel            int    `json:"channel,omitempty"`
	Muted              bool   `json:"muted,omitempty"`

	// HasProgram is true while a claim holds the cable that sends on the
	// port of a MidiClock or a Sequencer. A jack has no such cable.
	HasProgram bool `json:"hasProgram,omitempty"`

	// Connections is set only on a Source.
	Connections []portConnection `json:"connections,omitempty"`
	// Hears is set only on the port of a Sequencer, with the ports that its
	// program hears beside the clock.
	Hears []portConnection `json:"hears,omitempty"`
}

// ofProgram reports whether a program sends on the port and not a device.
func (s midiPortStatus) ofProgram() bool { return s.Clock != "" || s.Sequencer != "" }

// portConnection is one connection to or from another port. Error is
// the kernel's reason when Connected is false.
type portConnection struct {
	Port      string `json:"port"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

type midiConnection struct {
	APIVersion string               `json:"apiVersion,omitempty"`
	Kind       string               `json:"kind,omitempty"`
	Metadata   metadata             `json:"metadata"`
	Spec       midiConnectionSpec   `json:"spec"`
	Status     midiConnectionStatus `json:"status,omitzero"`
}

func (c *midiConnection) GetObjectMeta() objectMeta { return &c.Metadata }

type midiConnectionSpec struct {
	From connectionEnd `json:"from"`
	To   connectionEnd `json:"to"`
}

// connectionEnd is an object, so that a later version can select a port
// in another way beside the selector.
type connectionEnd struct {
	Selector string `json:"selector"`
}

// midiConnectionStatus is written only by the matcher. The pod on Node
// connects From to To, and it does nothing while Node is empty.
type midiConnectionStatus struct {
	From       string                 `json:"from,omitempty"`
	To         string                 `json:"to,omitempty"`
	Node       string                 `json:"node,omitempty"`
	Conditions []conditions.Condition `json:"conditions,omitempty"`
}
