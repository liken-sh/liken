package recording

import "time"

// SecondRecorder is how it goes with a recorder that saves something else than the
// tracks of the session.
type SecondRecorder struct {
	// Recorder is how far its pod got, as the field of the same name in Status.
	Recorder RecorderRun `json:"recorder,omitempty"`

	// StartedAt is the time of the first sample. The files begin at the same
	// sample as the session's.
	StartedAt *time.Time `json:"startedAt,omitempty"`

	Archive Archive `json:"archive,omitzero"`
}

// PodNotes is how it goes with the notes of the Sequencers that a session saves.
type PodNotes struct {
	// Sequencers are the ones that its recorder listens to. They are chosen once,
	// and the operator starts that recorder after it.
	Sequencers []string `json:"sequencers,omitempty"`

	// ResourceClaimName is the conductor's claim for the Sink, which the pod uses
	// too.
	ResourceClaimName string `json:"resourceClaimName,omitempty"`

	SecondRecorder
}
