package recording

import (
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

const RecorderKind = "Recorder"

// RecorderPath returns the API path of one Recorder.
func RecorderPath(namespace, name string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/recorders/" + name
}

// RecordersIn lists the Recorders of one namespace.
func RecordersIn(namespace string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/recorders"
}

// Recorder has the settings that every session of a studio repeats, and
// the screen that starts one.
type Recorder struct {
	APIVersion string         `json:"apiVersion,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Metadata   Metadata       `json:"metadata"`
	Spec       RecorderSpec   `json:"spec"`
	Status     RecorderStatus `json:"status,omitzero"`
}

func (r *Recorder) GetObjectMeta() objectMeta { return &r.Metadata }

// RecorderSpec is what a person asks for. A new Recording copies every
// field but Screen, so an edit applies to the next session.
type RecorderSpec struct {
	Studio   string   `json:"studio"`
	Channels Channels `json:"channels,omitzero"`
	Outbox   Volume   `json:"outbox"`
	Archive  Volume   `json:"archive"`
	TimeZone string   `json:"timeZone,omitempty"`

	// MaxDuration is a Go duration. The API server fills in the default,
	// 12h.
	MaxDuration string `json:"maxDuration,omitempty"`

	Screen *Screen `json:"screen,omitempty"`
}

// Screen is the pod that shows the state of the studio and reads a
// keyboard.
type Screen struct {
	// ResourceClaimTemplateName names a ResourceClaimTemplate in the
	// Recorder's namespace, with the requests display, render, and keyboard.
	ResourceClaimTemplateName string `json:"resourceClaimTemplateName"`

	// DarkAfter is a Go duration. DarkTime reads it. The API server fills in
	// the default, 10m.
	DarkAfter string `json:"darkAfter,omitempty"`
}

// DarkTime returns how long the screen shows nothing but Ready before it
// goes black, and false when it never does. That is also the answer for a
// value that nobody can read, because a black screen says nothing.
func (s RecorderSpec) DarkTime() (time.Duration, bool) {
	if s.Screen == nil {
		return 0, false
	}
	after, err := time.ParseDuration(s.Screen.DarkAfter)
	return after, err == nil && after > 0
}

// RecorderStatus is what the operator knows about the screen.
type RecorderStatus struct {
	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// NewRecording returns a Recording with the Recorder's settings.
func (r *Recorder) NewRecording(name string) *Recording {
	armed := true
	return &Recording{
		APIVersion: APIVersion, Kind: Kind,
		Metadata: Metadata{Name: name, Namespace: r.Metadata.Namespace},
		Spec: Spec{
			Studio: r.Spec.Studio, Armed: &armed, Channels: r.Spec.Channels, Outbox: r.Spec.Outbox, Archive: r.Spec.Archive,
			TimeZone: r.Spec.TimeZone, MaxDuration: r.Spec.MaxDuration,
		},
	}
}
