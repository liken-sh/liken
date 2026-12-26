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
// field but Screen, Live, and Tuner, so an edit applies to the next session.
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
	Live   *Live   `json:"live,omitempty"`
	Tuner  *Tuner  `json:"tuner,omitempty"`
}

// Tuner lets the screen show the pitch of the channels that somebody plays.
// Its pod then listens to the microphones all the time, also between sessions.
type Tuner struct {
	// ReferenceHertz is the pitch of A4. Reference reads it. The API server
	// fills in the default, 440.
	ReferenceHertz int `json:"referenceHertz,omitempty"`
}

// defaultReference is the pitch of A4 in ISO 16.
const defaultReference = 440

// Reference returns the pitch of A4 in hertz.
func (t Tuner) Reference() int {
	if t.ReferenceHertz <= 0 {
		return defaultReference
	}
	return t.ReferenceHertz
}

// Tunes returns the tuner of a Recorder, and nil when it has none or has no
// screen to show it on.
func (s RecorderSpec) Tunes() *Tuner {
	if s.Screen == nil {
		return nil
	}
	return s.Tuner
}

// Live is what the screen shows of the music between sessions. Notes are
// also shown during one.
type Live struct {
	// Levels come from the mixer, which measures its own inputs.
	Levels bool `json:"levels,omitempty"`
	// Notes come from the listener, a pod that claims MIDI ports.
	Notes bool `json:"notes,omitempty"`
}

// Shows returns what the screen of a Recorder shows live. Without a screen,
// that is nothing.
func (s RecorderSpec) Shows() Live {
	if s.Screen == nil || s.Live == nil {
		return Live{}
	}
	return *s.Live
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

// RecorderStatus is what the operator knows about the screen and the
// listener.
type RecorderStatus struct {
	// ListenerAddress is where the listener serves the notes, as ip:port.
	// It is empty while no listener runs.
	ListenerAddress string `json:"listenerAddress,omitempty"`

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
