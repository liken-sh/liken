// Package recording has the types of the Recording kind. A Recording is
// one session: which channels of a Studio to record, where the audio
// goes, and what the operator knows about it.
//
// recording-operator writes the status with these types. A program that
// creates Recordings, such as one that starts a session when a mixer
// turns on, can import the package, which links no Kubernetes client.
package recording

import (
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

const (
	APIGroup   = "recording.liken.sh"
	APIVersion = APIGroup + "/v1alpha1"
	Kind       = "Recording"

	// ListPath lists the Recordings of every namespace.
	ListPath = "/apis/" + APIVersion + "/recordings"
)

// Path returns the API path of one Recording.
func Path(namespace, name string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/recordings/" + name
}

// RecordingsIn returns the API path of the Recordings of one namespace.
func RecordingsIn(namespace string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/recordings"
}

// Metadata is the part of a Recording's metadata that the operator reads.
type Metadata struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace,omitempty"`
	UID               string            `json:"uid,omitempty"`
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	Generation        int64             `json:"generation,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	Finalizers        []string          `json:"finalizers,omitempty"`
	CreationTimestamp *time.Time        `json:"creationTimestamp,omitempty"`
	DeletionTimestamp *time.Time        `json:"deletionTimestamp,omitempty"`
}

func (m *Metadata) GetName() string            { return m.Name }
func (m *Metadata) GetNamespace() string       { return m.Namespace }
func (m *Metadata) GetResourceVersion() string { return m.ResourceVersion }

// objectMeta has the methods of memo.Meta in the kubernetes module. It is
// an alias of an interface literal, so GetObjectMeta satisfies that
// module's constraint without an import of its HTTP client.
type objectMeta = interface {
	GetNamespace() string
	GetName() string
	GetResourceVersion() string
}

// Recording is one session of a Studio.
type Recording struct {
	APIVersion string   `json:"apiVersion,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Metadata   Metadata `json:"metadata"`
	Spec       Spec     `json:"spec"`
	Status     Status   `json:"status,omitzero"`
}

func (r *Recording) GetObjectMeta() objectMeta { return &r.Metadata }

// Armed reports whether a person wants the session to go on. Deleting a
// Recording ends its session as setting armed to false does.
func (r *Recording) Armed() bool {
	return (r.Spec.Armed == nil || *r.Spec.Armed) && r.Metadata.DeletionTimestamp == nil
}

// Active reports whether the session should be recording. The operator
// ends one that reached its maxDuration, and such a Recording stays armed.
// A session that has an end never starts again.
func (r *Recording) Active() bool { return r.Armed() && r.Status.EndedAt == nil }

// Spec is what a person asks for. The CRD's CEL rules let only Armed,
// Markers, and MaxDuration change after the Recording is created.
type Spec struct {
	Studio string `json:"studio"`

	// Armed is true while the session lasts. The API server fills in the
	// default, true, so it is nil only in an object that never passed
	// through the API server.
	Armed *bool `json:"armed,omitempty"`

	Channels Channels `json:"channels,omitzero"`
	Outbox   Volume   `json:"outbox"`
	Archive  Volume   `json:"archive"`

	// TimeZone is an IANA name. Empty means UTC.
	TimeZone string `json:"timeZone,omitempty"`

	// MaxDuration is a Go duration, such as 12h. TimeLimit reads it. It is
	// a string, so that a Recording with a value that Go can't read is
	// still a Recording.
	MaxDuration string `json:"maxDuration,omitempty"`

	Markers []Marker `json:"markers,omitempty"`

	PlayAlong *BackingOf `json:"playAlong,omitempty"`

	// Song is the name of the Song in the same namespace that the session
	// records takes for. It is empty for every other session.
	Song string `json:"song,omitempty"`

	// Clock is nil for a session that has no clock to follow.
	Clock *ClockOf `json:"clock,omitempty"`

	// Chords says whose chords to save beside the tracks. NewRecording copies it from the
	// Recorder. A Recording says it itself, so it needs no Recorder.
	Chords *Chords `json:"chords,omitempty"`
}

// TimeLimit returns how long after its first sample the session ends by
// itself, and false when it doesn't.
func (s Spec) TimeLimit() (time.Duration, bool) {
	limit, err := time.ParseDuration(s.MaxDuration)
	return limit, err == nil && limit > 0
}

// Channels selects channels and groups of the Studio by name.
type Channels struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// Volume names a PersistentVolumeClaim in the Recording's namespace.
type Volume struct {
	ClaimName string `json:"claimName"`
}

// Marker names a moment of the session.
type Marker struct {
	Time  time.Time `json:"time"`
	Label string    `json:"label"`
}

// Phase summarizes the conditions for the printer column.
type Phase string

const (
	Pending   Phase = "Pending"
	Capturing Phase = "Recording"
	Archiving Phase = "Archiving"
	Finished  Phase = "Finished"
)

// Status is what the operator knows about the session.
type Status struct {
	Phase Phase `json:"phase,omitempty"`

	// StartedAt is the time of the first sample. It is nil until there is
	// audio.
	StartedAt *time.Time `json:"startedAt,omitempty"`

	// EndedAt is when the operator found that the session had ended. It
	// then stops the recorder, so the audio normally ends at the same time.
	EndedAt *time.Time `json:"endedAt,omitempty"`

	// Gaps is the number of gaps that the recorder has filled with
	// silence. It is nil until there is audio.
	Gaps *int `json:"gaps,omitempty"`

	// Length is how long each track is, as a Go duration. The operator
	// learns it from the archive's report.
	Length string `json:"length,omitempty"`

	// SampleRate is the rate of the files in Hz. It is 0 until there is audio.
	SampleRate int64 `json:"sampleRate,omitempty"`

	// Frames is how long each file is. It is 0 until the session ends, and
	// then what the recorder said last. The archive's report has the exact
	// number, which is a little higher.
	Frames int64 `json:"frames,omitempty"`

	// Tempo has the beats at which the tempo of the clock changed, in the order
	// of their frames. It is empty for a session without a bar of a clock.
	Tempo []TempoChange `json:"tempo,omitempty"`

	Snapshot *Snapshot   `json:"snapshot,omitempty"`
	Recorder RecorderRun `json:"recorder,omitempty"`

	// RecorderAddress is where the recorder serves its state and its
	// levels, as ip:port. It is empty while no recorder's pod runs.
	RecorderAddress string `json:"recorderAddress,omitempty"`

	// RecorderPorts has the requests of the MIDI ports that this recorder
	// has. Each one is the Request of ports in the snapshot. A recorder
	// that starts while a keyboard is unplugged doesn't have its port.
	RecorderPorts []string `json:"recorderPorts,omitempty"`

	Archive Archive `json:"archive,omitzero"`

	PlayAlong Backing `json:"playAlong,omitzero"`

	// Pods is empty for a session without a Sequencer.
	Pods PodNotes `json:"pods,omitzero"`

	// Chords is empty for a session without spec.chords.
	Chords SavedChords `json:"chords,omitzero"`

	Conditions []conditions.Condition `json:"conditions,omitempty"`
}

// RecorderRun is how far the recorder of a session got. The outbox can
// have audio only after a recorder ran. It is empty before the first pod
// exists, and again after a pod that is gone and never ran.
type RecorderRun string

const (
	RecorderCreated RecorderRun = "Created"
	RecorderStarted RecorderRun = "Started"
)

// Snapshot is the wiring of the Studio at the moment the operator chose
// the session's interface. The whole session uses it, so an edit of the
// Studio changes nothing in a session that has one.
type Snapshot struct {
	// TakenAt orders the Recordings that want one interface. It has the
	// full precision of the clock.
	TakenAt time.Time `json:"takenAt"`

	// Source is the audio.liken.sh Source, and Class and Selector request
	// its device.
	Source   string `json:"source"`
	Class    string `json:"class"`
	Selector string `json:"selector"`

	// Mixer is empty for an interface that isn't a Mixer.
	Mixer string `json:"mixer,omitempty"`

	Tracks   []Track   `json:"tracks"`
	Channels []Channel `json:"channels"`
	Groups   []Group   `json:"groups,omitempty"`

	// Instruments has every instrument of the Studio, also the ones whose
	// ports weren't there.
	Instruments []Instrument `json:"instruments,omitempty"`

	// PlayAlong is nil for a session that doesn't save the song.
	PlayAlong *BackingSource `json:"playAlong,omitempty"`

	// Chords has the inputs of spec.chords, in their order.
	Chords []ChordInput `json:"chords,omitempty"`
}

// ChordInput is a name of the Studio whose chords a session saves.
type ChordInput struct {
	Name string `json:"name"`

	// Tracks has the tracks that carry its sound. It is empty when the session records none.
	Tracks []string `json:"tracks,omitempty"`
}

// SavedChords is how it goes with the file of the chords.
type SavedChords struct {
	// File is its path in the archive claim. It is empty until the archive has it.
	File string `json:"file,omitempty"`

	// Model is the name of the net that named the chords.
	Model string `json:"model,omitempty"`

	// Job and Failure are the only fields of these that are set.
	Archive
}

// Track is a channel that the session records.
type Track struct {
	Number int    `json:"number"`
	Name   string `json:"name"`

	// Tap is where the mixer takes the signal of the channel, in the
	// mixer's own notation. It is empty for an interface that isn't a
	// Mixer.
	Tap string `json:"tap,omitempty"`
}

// Instrument is an instrument of the Studio whose notes a session can save
// beside its sound.
type Instrument struct {
	Name        string `json:"name"`
	Synthesizer string `json:"synthesizer,omitempty"`

	// Returns has the tracks that carry the instrument's sound.
	Returns []string `json:"returns,omitempty"`

	Ports []Port `json:"ports,omitempty"`
	Parts []Part `json:"parts,omitempty"`
}

// Port is a MidiPort whose messages the recorder saves.
type Port struct {
	Name string `json:"name"`

	// Role is PlayedFrom or Out, as in the Studio.
	Role string `json:"role"`

	// Request is the name of the port's request in the session's claim for
	// MIDI. It is unique in the session, and a port's name is unique only
	// in its instrument.
	Request string `json:"request"`

	Class    string `json:"class"`
	Selector string `json:"selector"`
}

// Part is the sound that a MIDI channel of an instrument plays.
type Part struct {
	Number  int    `json:"number"`
	Channel int    `json:"channel"`
	Patch   string `json:"patch"`
}

// Channel is one channel of the Source, counted from 1.
type Channel struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// Group is a group of the Studio as its spec has it.
type Group struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// Archive is the progress of the Jobs that move the session out of the
// outbox.
type Archive struct {
	// Directory is the session's path in the archive claim. The operator
	// writes it before the first Job, so every Job uses the same one.
	Directory string `json:"directory,omitempty"`

	// Markers is the hash of the markers that the last successful Job
	// wrote to session.yaml. While it is empty, no Job has succeeded.
	Markers string `json:"markers,omitempty"`

	// Job is the UID of the last Job whose result is in this status.
	Job string `json:"job,omitempty"`

	Failure *Failure `json:"failure,omitempty"`
}

// Failure is the last failed Job.
type Failure struct {
	// Command is the recorder's command that the Job ran.
	Command string `json:"command"`
	Reason  string `json:"reason"`
	Message string `json:"message"`

	// Attempts is the number of Jobs that failed in a row.
	Attempts int `json:"attempts"`

	// RetryAt is when the next Job starts. It is nil for a failure that a
	// person has to fix first.
	RetryAt *time.Time `json:"retryAt,omitempty"`
}
