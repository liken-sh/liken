// Package studio has the types of the Studio and Mixer kinds, and the
// functions that turn the names of a studio's channels and groups into
// an ordered list of channels.
//
// studio-operator writes the status of both kinds with these types.
// Another program that reads a Studio, such as recording-operator,
// imports the package so that a name selects the same channels in both.
//
// To record from a Studio, take each entry from Studio.ReadySource, and
// make a ResourceClaim from its class and selector. Before you use the
// device that the scheduler allocated, compare the name in its source
// attribute with the entry's Source. The two can differ. A changed
// Mixer selects another interface without a new generation of the
// Studio, and the devices of a cluster change between the operator's
// evaluation and the scheduler's.
//
// To record the notes of an instrument too, take the instruments from
// Studio.CurrentInstruments, and claim the ports of
// InstrumentStatus.NotePorts the same way.
//
// To play along to a song, take the backing tracks from
// Studio.CurrentBackingTracks. A program that only needs to know which
// channels carry a song reads StudioSpec.BackingChannelNames.
//
// The package imports only the standard library and
// kubernetes/conditions, so a program that links it links no client.
package studio

import (
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

const (
	APIGroup   = "studio.liken.sh"
	APIVersion = APIGroup + "/v1alpha1"

	// ConditionReady is the condition of a Studio that ReadySource
	// reads, and of a Mixer.
	ConditionReady = "Ready"

	StudioKind = "Studio"
	MixerKind  = "Mixer"

	// StudiosPath lists the Studios of every namespace.
	StudiosPath = "/apis/" + APIVersion + "/studios"
	MixersPath  = "/apis/" + APIVersion + "/mixers"
)

// StudioPath returns the API path of one Studio.
func StudioPath(namespace, name string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/studios/" + name
}

// MixerPath returns the API path of one Mixer.
func MixerPath(name string) string { return MixersPath + "/" + name }

// Metadata is the part of an object's metadata that this package's
// importers read.
type Metadata struct {
	Name            string `json:"name"`
	Namespace       string `json:"namespace,omitempty"`
	UID             string `json:"uid,omitempty"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
	Generation      int64  `json:"generation,omitempty"`

	CreationTimestamp time.Time `json:"creationTimestamp,omitzero"`
}

func (m *Metadata) GetName() string            { return m.Name }
func (m *Metadata) GetNamespace() string       { return m.Namespace }
func (m *Metadata) GetResourceVersion() string { return m.ResourceVersion }

// objectMeta has the methods of memo.Meta in the kubernetes module. It
// is an alias of an interface literal, so GetObjectMeta satisfies that
// module's constraint without an import of its HTTP client.
type objectMeta = interface {
	GetNamespace() string
	GetName() string
	GetResourceVersion() string
}

// Studio is the wiring of one studio: which channel of which audio
// interface each instrument or microphone is plugged into.
type Studio struct {
	APIVersion string       `json:"apiVersion,omitempty"`
	Kind       string       `json:"kind,omitempty"`
	Metadata   Metadata     `json:"metadata"`
	Spec       StudioSpec   `json:"spec"`
	Status     StudioStatus `json:"status,omitzero"`
}

func (s *Studio) GetObjectMeta() objectMeta { return &s.Metadata }

type StudioSpec struct {
	Sources     []SourceEntry `json:"sources"`
	Groups      []Group       `json:"groups,omitempty"`
	Instruments []Instrument  `json:"instruments,omitempty"`

	// Playback names the channels that a computer plays on. Any number of
	// programs can use one entry.
	Playback []Playback `json:"playback,omitempty"`

	BackingTracks []BackingTrack `json:"backingTracks,omitempty"`
}

// SourceEntry is one audio interface of the studio and the channels of
// it that have something plugged in. It has either Mixer, or Name and
// Source. The CRD's CEL rules enforce that.
type SourceEntry struct {
	// Mixer names a Mixer, whose spec.source selects the interface.
	Mixer string `json:"mixer,omitempty"`

	// Name names an entry whose interface isn't a Mixer, and Source
	// selects that interface.
	Name   string          `json:"name,omitempty"`
	Source *SourceSelector `json:"source,omitempty"`

	Channels []Channel `json:"channels"`
}

// EntryName returns the name that the status and a WiredChannel use for
// the entry: the name of its Mixer, or the entry's own name.
func (e SourceEntry) EntryName() string {
	if e.Mixer != "" {
		return e.Mixer
	}
	return e.Name
}

// SourceSelector selects one capture device the way a request of a
// ResourceClaim does, with the name of a DeviceClass and one CEL
// selector.
type SourceSelector struct {
	Class    string `json:"class"`
	Selector string `json:"selector"`
}

// Channel names one channel of an interface. Number counts from 1 in
// the order of the interface's capture stream.
type Channel struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// Group names a set of channels and other groups.
type Group struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// StudioStatus is what studio-operator found for a Studio.
type StudioStatus struct {
	// Sources has one entry for each entry of spec.sources, in the same
	// order.
	Sources []SourceStatus `json:"sources,omitempty"`

	// Groups has the channels of each group after expansion. It is
	// empty while WiringValid is False.
	Groups []GroupChannels `json:"groups,omitempty"`

	// Instruments has one entry for each entry of spec.instruments, in
	// the same order. Read it through Studio.CurrentInstruments.
	Instruments []InstrumentStatus `json:"instruments,omitempty"`

	// Playback has one entry for each entry of spec.playback, in the same
	// order. Read it through Studio.CurrentPlayback.
	Playback []PlaybackStatus `json:"playback,omitempty"`

	// BackingTracks has one entry for each entry of spec.backingTracks,
	// in the same order. Read it through Studio.CurrentBackingTracks.
	BackingTracks []BackingTrackStatus `json:"backingTracks,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// SourceFor returns the status of the entry of spec.sources that has
// this name (SourceEntry.EntryName), and false when there is none. The
// entry can be out of date or not usable. A program that records from it
// uses Studio.ReadySource, which checks both.
func (s StudioStatus) SourceFor(entry string) (SourceStatus, bool) {
	for _, source := range s.Sources {
		if source.Name == entry {
			return source, true
		}
	}
	return SourceStatus{}, false
}

// NotReadyError says why a Studio can't be used now.
type NotReadyError struct {
	Studio string

	// Reason and Message are from the Studio's Ready condition. Reason is
	// empty when the operator hasn't written that condition for the
	// current spec, and Message then says so.
	Reason  string
	Message string
}

func (e *NotReadyError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("the Studio %q isn't ready: %s", e.Studio, e.Message)
	}
	return fmt.Sprintf("the Studio %q isn't ready: %s: %s", e.Studio, e.Reason, e.Message)
}

// ReadySource returns the status of the entry of spec.sources that has
// this name, when the Studio is Ready and the operator has seen its
// current spec. Otherwise the error is a *NotReadyError, or says that the
// Studio has no such entry.
func (s *Studio) ReadySource(entry string) (SourceStatus, error) {
	refuse := func(reason, message string) (SourceStatus, error) {
		return SourceStatus{}, &NotReadyError{Studio: s.Metadata.Name, Reason: reason, Message: message}
	}
	ready, found := conditions.Find(s.Status.Conditions, ConditionReady)
	switch {
	case !found:
		return refuse("", "studio-operator hasn't written its Ready condition yet")
	case ready.ObservedGeneration != s.Metadata.Generation:
		return refuse("", fmt.Sprintf("its Ready condition is for generation %d, and the spec is at generation %d", ready.ObservedGeneration, s.Metadata.Generation))
	case ready.Status != conditions.True:
		return refuse(ready.Reason, ready.Message)
	}
	source, exists := s.Status.SourceFor(entry)
	if !exists {
		return SourceStatus{}, fmt.Errorf("the Studio %q has no entry named %q in status.sources", s.Metadata.Name, entry)
	}
	return source, nil
}

// SourceStatus is the interface behind one entry of spec.sources, and
// what its mixer reports about each named channel.
type SourceStatus struct {
	// Name is the entry's name (SourceEntry.EntryName).
	Name string `json:"name"`

	SelectedSource `json:",inline"`

	Channels []ChannelStatus `json:"channels,omitempty"`
}

// SelectedSource is the result of a SourceSelector. Class and Selector
// are the ones that the operator evaluated, so a ResourceClaim made
// from them requests the same device. Both are empty when the entry
// names a Mixer that doesn't exist.
type SelectedSource struct {
	Class    string `json:"class,omitempty"`
	Selector string `json:"selector,omitempty"`

	// Source is the name of the audio.liken.sh Source that the selector
	// matched, and Node is the machine that has it. Both are empty
	// until the selector matches exactly one device, and that device
	// is a Source that exists.
	Source string `json:"source,omitempty"`
	Node   string `json:"node,omitempty"`
}

// ChannelStatus is one named channel beside what its mixer reports for
// it. The last three fields are empty for an interface that isn't a
// Mixer, and for a value that the operator hasn't read.
type ChannelStatus struct {
	Number int    `json:"number"`
	Name   string `json:"name"`

	Capture `json:",inline"`
}

// Capture is what a mixer sends on one channel of its audio interface.
type Capture struct {
	// Signal is the mixer's label of the signal, such as Ch01 or Bus1.
	Signal string `json:"signal,omitempty"`

	// MixerName is the name that the mixer has for the input, when the
	// signal is an input.
	MixerName string `json:"mixerName,omitempty"`

	// Tap is the point in the signal path where the mixer takes the
	// signal, in the mixer's own notation.
	Tap string `json:"tap,omitempty"`
}

// GroupChannels is a group of spec.groups with the names of its
// channels, in the order of the wiring and without duplicates.
type GroupChannels struct {
	Name     string   `json:"name"`
	Channels []string `json:"channels"`
}
