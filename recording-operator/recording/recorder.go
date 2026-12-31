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
// field but Screen, Live, Tuner, PlayAlong, Layers, Pads, and Clock, so an edit
// applies to the next session.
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

	PlayAlong *PlayAlong `json:"playAlong,omitempty"`
	Chords    *Chords    `json:"chords,omitempty"`

	Layers *Layers `json:"layers,omitempty"`

	Pads  *Pads  `json:"pads,omitempty"`
	Clock *Clock `json:"clock,omitempty"`
}

// Layers lets somebody record a Song in layers. PlaysLayers reads it.
type Layers struct {
	// Playback is the name of an entry of the Studio's playback, on which the
	// layers and the click play.
	Playback string `json:"playback"`

	// RoundTrip is a Go duration in milliseconds, such as 6.08ms. Late reads
	// it.
	RoundTrip string `json:"roundTrip,omitempty"`
}

// PlaysLayers returns the settings for songs in layers, and nil when they are
// off. They need a screen, because its keys are what records a layer.
func (s RecorderSpec) PlaysLayers() *Layers {
	if s.Screen == nil || s.Layers == nil || s.Layers.Playback == "" {
		return nil
	}
	return s.Layers
}

// MutesInputs reports whether the keys of the screen mute inputs of a mixer: the
// ones of the live view with layers, and the phone of a song that somebody plays
// along to.
func (s RecorderSpec) MutesInputs() bool { return s.PlaysLayers() != nil || s.PlaysAlong() != nil }

// Late returns how much later than PipeWire says a sound comes back through
// the converters of the mixer, and false when nobody has measured it.
func (l Layers) Late() (time.Duration, bool) {
	late, err := time.ParseDuration(l.RoundTrip)
	return late, err == nil && late >= 0
}

// PlayAlong takes parts out of a song that plays, so that somebody in the room
// can play them. PlaysAlong reads it.
//
// Every field is optional. The keys of the parts write Without with a field
// manager of their own, so when somebody takes playAlong out of the manifest
// that they applied, Without stays behind alone. That has to be valid.
type PlayAlong struct {
	// BackingTrack is the name of a backing track of the Studio.
	BackingTrack string         `json:"backingTrack,omitempty"`
	Model        PlayAlongModel `json:"model,omitzero"`

	// Without has the names of the parts that nobody hears.
	Without []string `json:"without,omitempty"`
}

// PlayAlongModel is what splits a song into its parts.
type PlayAlongModel struct {
	// Image has only files: model.json and the weights that it names.
	Image string `json:"image,omitempty"`
}

// PlaysAlong returns the settings for playing along, and nil when it is off.
// It needs a backing track and a model, and a screen, whose pod tells the
// splitter which parts are out.
func (s RecorderSpec) PlaysAlong() *PlayAlong {
	if s.Screen == nil || s.PlayAlong == nil || s.PlayAlong.BackingTrack == "" || s.PlayAlong.Model.Image == "" {
		return nil
	}
	return s.PlayAlong
}

// Chords is about the chord finder, a pod of its own that finds the chords of some inputs.
type Chords struct {
	// Inputs has names of the Studio. Without any, there is no chord finder. When several
	// sound, the first one in the list is on the line of the live view.
	Inputs []string `json:"inputs,omitempty"`

	// Playback is an entry of the Studio's spec.playback. The chord finder reaches the audio
	// interface through the machine that has it. Without a name, it's the first one.
	Playback string `json:"playback,omitempty"`

	// Model is a net in place of the chord finder's own.
	Model ChordsModel `json:"model,omitzero"`
}

// ChordsModel is an image that has only files: model.json and the weights that it names.
type ChordsModel struct {
	Image string `json:"image,omitempty"`
}

// ChordsModelImage returns the image of the chord finder's model, or nothing.
func (s RecorderSpec) ChordsModelImage() string {
	if s.Chords == nil {
		return ""
	}
	return s.Chords.Model.Image
}

// ChordInputs returns the inputs whose chords the screen shows, and none without a screen.
func (s RecorderSpec) ChordInputs() []string {
	if s.Screen == nil || s.Chords == nil {
		return nil
	}
	return s.Chords.Inputs
}

// FindsChords reports whether the Recorder has a chord finder.
func (s RecorderSpec) FindsChords() bool { return len(s.ChordInputs()) > 0 }

// Tuner lets the screen show the pitch of the channels that somebody plays.
// A pod of its own then listens to the microphones all the time, also between
// sessions.
type Tuner struct {
	// Inputs has names of the Studio. Without any, the tuner hears every channel that the
	// Recorder records.
	Inputs []string `json:"inputs,omitempty"`

	// Playback is an entry of the Studio's spec.playback. The tuner reaches the audio
	// interface through the machine that has it. Without a name, it's the first one.
	Playback string `json:"playback,omitempty"`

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

// SequencerListener is where the notes of the Sequencers are, and whose.
type SequencerListener struct {
	// Address is an ip:port.
	Address string `json:"address"`

	// Sequencers has the names of the ones that it listens to.
	Sequencers []string `json:"sequencers"`
}

// RecorderStatus is what the operator knows about the screen, the listeners,
// the tuner, the chord finder, the splitter, and the player.
type RecorderStatus struct {
	// ListenerAddress is where the listener serves the notes, as ip:port.
	// It is empty while no listener runs.
	ListenerAddress string `json:"listenerAddress,omitempty"`

	// SequencerListener is the listener of what the Sequencers play. It is nil while
	// none runs.
	SequencerListener *SequencerListener `json:"sequencerListener,omitempty"`

	// TunerAddress is where the tuner serves the pitches, as ip:port. It is
	// empty while no tuner runs.
	TunerAddress string `json:"tunerAddress,omitempty"`

	// ChordsAddress is where the chord finder serves the chords, as ip:port. It is
	// empty while none runs.
	ChordsAddress string `json:"chordsAddress,omitempty"`

	// SplitterAddress is where the splitter serves its state, as ip:port. It
	// is empty while no splitter runs.
	SplitterAddress string `json:"splitterAddress,omitempty"`

	// PlayerAddress is where the player of the layers serves its state, as
	// ip:port. It is empty while no player runs.
	PlayerAddress string `json:"playerAddress,omitempty"`

	// ConductorAddress is where the conductor of the clock serves its state, as
	// ip:port. It is empty while no conductor runs.
	ConductorAddress string `json:"conductorAddress,omitempty"`

	// PlayAlong is absent until the splitter has read the model of the spec.
	PlayAlong *PlayAlongStatus `json:"playAlong,omitempty"`

	// Clock is absent while no conductor runs.
	Clock *ClockStatus `json:"clock,omitempty"`

	// LastStart is the last start that Clock had. It stays when the conductor's pod
	// is gone, so that the next pod doesn't act on the same startAt again.
	LastStart *LastStart `json:"lastStart,omitempty"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// PlayAlongNode is the name of the PipeWire node on which the splitter offers
// the whole song and its parts. Its channels are the left and the right side of
// the song, and then of each part in the order of PlayAlongStatus.Parts.
const PlayAlongNode = "liken.play-along"

// PlayAlongStatus is what the splitter said about its model. It stays while the
// splitter restarts.
type PlayAlongStatus struct {
	// Image is the image of the model that the rest is about.
	Image string `json:"image"`
	Model string `json:"model"`
	Node  string `json:"node"`

	// ResourceClaimName is the splitter's claim for the Sink. Another pod in
	// the namespace that uses it reaches the PipeWire that has the node.
	ResourceClaimName string `json:"resourceClaimName"`

	// Parts are in the order of the model.
	Parts []PlayAlongPart `json:"parts"`
}

// PlayAlongPart is a part of a song, such as vocals. Key is the letter that
// takes it out and brings it back, from a to z. It is empty for a part without
// one.
type PlayAlongPart struct {
	Name string `json:"name"`
	Key  string `json:"key,omitempty"`
}

// NewRecording returns a Recording with the Recorder's settings.
func (r *Recorder) NewRecording(name string) *Recording {
	armed := true
	var clock *ClockOf
	if r.Spec.SendsClock() != nil {
		clock = &ClockOf{Recorder: r.Metadata.Name}
	}
	var chords *Chords
	if r.Spec.Chords != nil && len(r.Spec.Chords.Inputs) > 0 {
		chords = &Chords{Inputs: r.Spec.Chords.Inputs, Model: r.Spec.Chords.Model}
	}
	return &Recording{
		APIVersion: APIVersion, Kind: Kind,
		Metadata: Metadata{Name: name, Namespace: r.Metadata.Namespace},
		Spec: Spec{
			Studio: r.Spec.Studio, Armed: &armed, Channels: r.Spec.Channels, Outbox: r.Spec.Outbox, Archive: r.Spec.Archive,
			TimeZone: r.Spec.TimeZone, MaxDuration: r.Spec.MaxDuration, Clock: clock, Chords: chords,
		},
	}
}
