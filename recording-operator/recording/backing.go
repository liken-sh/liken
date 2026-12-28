package recording

// The backing track that a session plays along to, which a second recorder
// saves with its parts. Its files have a directory of their own beside the
// session's, and nothing that happens to them changes the session. A Song is
// something else: the layers that somebody records themselves (song.go).

import "time"

// BackingOf says whose backing track a session saves.
type BackingOf struct {
	// Recorder is the name of a Recorder in the same namespace, whose splitter
	// plays the song.
	Recorder string `json:"recorder"`
}

// BackingSource is what the splitter offered when the session began. The whole
// session uses it.
type BackingSource struct {
	// Model is the name of the model that splits the song.
	Model string `json:"model"`

	// Node is the PipeWire node that carries the song and its parts.
	Node string `json:"node"`

	// ResourceClaimName is the splitter's claim for the Sink, which the song's
	// pod uses too.
	ResourceClaimName string `json:"resourceClaimName"`

	// Parts are in the order of the node's channels. The left and the right
	// side of the whole song come before them.
	Parts []string `json:"parts"`
}

// Song is how the recording of the song is going.
type Backing struct {
	// Without has which parts nobody heard, from each time on. The first
	// entry is from the start of the session.
	Without []Without `json:"without,omitempty"`

	// Recorder is how far the pod got that saves the song, as the field of
	// the same name in Status.
	Recorder RecorderRun `json:"recorder,omitempty"`

	// StartedAt is the time of the first sample. The files begin at the same
	// sample as the session's.
	StartedAt *time.Time `json:"startedAt,omitempty"`

	Archive Archive `json:"archive,omitzero"`
}

// Without is a choice of the parts that nobody hears.
type Without struct {
	Time  time.Time `json:"time"`
	Parts []string  `json:"parts"`
}
