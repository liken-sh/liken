package main

// The Go types of Sequencer.

import "github.com/liken-sh/liken/kubernetes/conditions"

// channelAnnotation is on the claim of a Sequencer. The driver reads the
// channel there, because the spec can change before the claim ends.
const channelAnnotation = domain + "/channel"

const (
	sequencerKind  = "Sequencer"
	sequencersPath = "/apis/" + apiVersion + "/sequencers"
)

func sequencerPath(namespace, name string) string {
	return "/apis/" + apiVersion + "/namespaces/" + namespace + "/sequencers/" + name
}

type sequencerObject struct {
	APIVersion string          `json:"apiVersion,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Metadata   metadata        `json:"metadata"`
	Spec       sequencerSpec   `json:"spec"`
	Status     sequencerStatus `json:"status,omitzero"`
}

func (s *sequencerObject) GetObjectMeta() objectMeta { return &s.Metadata }

type sequencerSpec struct {
	Image string  `json:"image"`
	Clock string  `json:"clock"`
	Plays plays   `json:"plays"`
	Hears []hears `json:"hears,omitempty"`
	// Files are for a program that plays files. Without them, it's nil.
	Files   *sequencerFiles `json:"files,omitempty"`
	Pattern string          `json:"pattern,omitempty"`
	Muted   bool            `json:"muted,omitempty"`
}

// plays has a Synthesizer or a selector, and the CRD refuses both.
type plays struct {
	Synthesizer string `json:"synthesizer,omitempty"`
	Selector    string `json:"selector,omitempty"`
	Channel     int    `json:"channel"`
}

// sequencerStatus is written only by the matcher. The pod on Node makes
// the cables of the program, and follows Restarts and Patterns.
type sequencerStatus struct {
	Node string `json:"node,omitempty"`
	// Port is the MidiPort of the output, and Destination the one that it
	// plays.
	Port        string `json:"port,omitempty"`
	Destination string `json:"destination,omitempty"`
	// Hears has the port of each entry of the spec.
	Hears []heardPort `json:"hears,omitempty"`

	Restarts int       `json:"restarts"`
	Patterns []pattern `json:"patterns,omitempty"`
	// Pattern is what a program with files plays while the spec has no pattern.
	Pattern string `json:"pattern,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// pattern is an entry of the image's /sequencer.yaml. One without a meter
// plays in every meter.
type pattern struct {
	Name    string `json:"name"`
	Style   string `json:"style,omitempty"`
	Program int    `json:"program"`
	meter
	QuarterNotesPerMinute float64 `json:"quarterNotesPerMinute,omitempty"`
}

// fits reports whether the pattern plays in a clock's meter. A clock that
// never ran has none, and then nobody knows yet.
func (p pattern) fits(clock meter) bool {
	return p.meter == (meter{}) || clock == (meter{}) || p.meter == clock
}

// patternNamed returns the pattern that the spec selects.
func (s *sequencerObject) patternNamed() (pattern, bool) {
	for _, each := range s.Status.Patterns {
		if each.Name == s.Spec.Pattern {
			return each, true
		}
	}
	return pattern{}, false
}
