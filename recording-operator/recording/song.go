package recording

import (
	"math"
	"slices"
	"time"
)

const SongKind = "Song"

// SongPath returns the API path of one Song.
func SongPath(namespace, name string) string {
	return "/apis/" + APIVersion + "/namespaces/" + namespace + "/songs/" + name
}

// Song is music that somebody records in layers. It has no sound itself: each
// take names a stretch of a Recording. Nothing here changes or deletes a file.
type Song struct {
	APIVersion string     `json:"apiVersion,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Metadata   Metadata   `json:"metadata"`
	Spec       SongSpec   `json:"spec"`
	Status     SongStatus `json:"status,omitzero"`
}

func (s *Song) GetObjectMeta() objectMeta { return &s.Metadata }

// SongSpec is what the keys of a screen write, and people with kubectl. Every
// place in it is a frame at SampleRate, and frame 0 is the start of the song.
// Only Take.From, Take.Frames, and Break.From count the frames of a Recording's files.
type SongSpec struct {
	// Recorder is the name of the Recorder in the same namespace that plays
	// the song and starts its Recordings. It can't change.
	Recorder string `json:"recorder"`

	// SampleRate can't change, because every place would move.
	SampleRate int64 `json:"sampleRate"`

	// Title is the name that a person gave the song. Date is its other name.
	Title string `json:"title,omitempty"`

	// Click is nil for a song without a tempo.
	Click *Click `json:"click,omitempty"`

	// Grid is nil for a song whose first layer had no click and no count-in. It
	// counts only while the song has a layer, so read PlayedTo.
	Grid *Grid `json:"grid,omitempty"`

	// Sections are the places that the arrows go to. Flags is their old name. An
	// object from before the rename still has it, so read Places and write with
	// SetPlaces.
	Sections []Section `json:"sections,omitempty"`
	Flags    []Section `json:"flags,omitempty"`

	Layers []Layer `json:"layers,omitempty"`
	Takes  []Take  `json:"takes,omitempty"`
}

// Places returns the sections of a song, under either name.
func (s *SongSpec) Places() []Section {
	if len(s.Sections) > 0 {
		return s.Sections
	}
	return s.Flags
}

// Click is the metronome of a song.
type Click struct {
	// BeatsPerMinute counts the clicks, so it counts eighths in 6/8.
	BeatsPerMinute float64 `json:"beatsPerMinute"`

	// Beats and Unit are the time signature. 6 and 8 are 6/8.
	Beats int `json:"beats"`
	Unit  int `json:"unit"`

	// Muted doesn't reach the count-in.
	Muted bool `json:"muted"`

	// CountInBars is 0 for no count-in. It is always in the JSON, because the
	// API server fills in 1 for a missing one.
	CountInBars int `json:"countInBars"`
}

// Grid is the tempo that the layers were played to, with beat 1 at the start.
// Another tempo of the Click doesn't change it.
type Grid struct {
	BeatsPerMinute float64 `json:"beatsPerMinute"`
}

// KeptLayers returns the layers that aren't deleted, in their order.
func (s *SongSpec) KeptLayers() []Layer {
	return slices.DeleteFunc(slices.Clone(s.Layers), func(l Layer) bool { return l.Deleted })
}

// PlayedTo returns the tempo that the layers were played to, or nil. A song
// whose layers are all deleted has none, and its next layer decides again.
func (s *SongSpec) PlayedTo() *Grid {
	if len(s.KeptLayers()) == 0 {
		return nil
	}
	return s.Grid
}

// Section marks a place in the song. While the song is open on a screen, the
// letter of a section that somebody removed isn't given to another one. After
// that it is free.
type Section struct {
	Letter string `json:"letter"`
	Name   string `json:"name,omitempty"`
	At     int64  `json:"at"`
}

// Layer is one musical line.
type Layer struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	// Take is the id of the take that the layer plays. A layer without one, or
	// with one that is thrown away, is silent.
	Take string `json:"take,omitempty"`

	Muted  bool `json:"muted"`
	Soloed bool `json:"soloed"`

	// Deleted hides the layer with its takes, and changes none of them. It keeps
	// its place, so false brings back the same layer.
	Deleted bool `json:"deleted,omitempty"`
}

// Take is one attempt at a layer: a stretch of a Recording, and its place in
// the song.
type Take struct {
	ID string `json:"id"`

	// Number counts the takes of a layer from 1. No other take of the layer
	// ever gets it.
	Number int    `json:"number"`
	Layer  string `json:"layer"`

	// Inputs has the names of tracks of the Recording.
	Inputs    []string      `json:"inputs"`
	Recording TakeRecording `json:"recording"`

	// From is the first frame in the files of the Recording, at the rate of
	// that Recording. Frames is nil while nobody has written an end, and
	// Song.End then says where the take ends.
	From   int64  `json:"from"`
	Frames *int64 `json:"frames,omitempty"`

	// At is the frame of the song at which the take begins. It is negative for
	// a take that somebody began in the count-in.
	At int64 `json:"at"`

	// Breaks are the places at which the session lost sound, in their order. The
	// files don't have that time, so the rest of the take is later in the song. It is
	// one take all the same.
	Breaks []Break `json:"breaks,omitempty"`

	// Over is the id of the take that this one replaces a stretch of.
	Over string `json:"over,omitempty"`

	// ThrownAway hides the take. Its sound stays.
	ThrownAway bool `json:"thrownAway,omitempty"`
}

// Break is a frame of a take's files from which on the take has another place in the
// song. Both count as From and At of the take do.
type Break struct {
	From int64 `json:"from"`
	At   int64 `json:"at"`
}

// TakeRecording identifies the Recording of a take. The files have the uid in
// the outbox, also after somebody deleted the Recording and made another one
// with the same name.
type TakeRecording struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
}

// SongStatus is what the programs found out about the takes.
type SongStatus struct {
	// Recordings has an entry for each Recording that a take names. An entry
	// stays when somebody deletes the Recording.
	Recordings []SongRecording `json:"recordings,omitempty"`

	// Chords has the chords that the chord finder heard in the takes, each one found once.
	// control writes them.
	Chords []TakeChords `json:"chords,omitempty"`
}

// SongRecording says where the files of a Recording are.
type SongRecording struct {
	Name string `json:"name"`
	UID  string `json:"uid"`

	// StartedAt is when the Recording began. It is nil until the recorder has
	// audio.
	StartedAt *time.Time `json:"startedAt,omitempty"`

	// SampleRate is the rate of the files. It is 0 until the recorder has
	// audio.
	SampleRate int64 `json:"sampleRate,omitempty"`

	// Frames is how long each file is. It is 0 until the session is over.
	Frames int64 `json:"frames,omitempty"`

	// Archive is nil until the archive has the files. They are in the outbox
	// until then.
	Archive *SongArchive `json:"archive,omitempty"`
}

// SongArchive is the directory of a session in the archive.
type SongArchive struct {
	ClaimName string `json:"claimName"`
	Directory string `json:"directory"`
}

// Take returns the take with this id, or nil.
func (s *Song) Take(id string) *Take {
	at := slices.IndexFunc(s.Spec.Takes, func(t Take) bool { return t.ID == id })
	if at < 0 {
		return nil
	}
	return &s.Spec.Takes[at]
}

// Recording returns what the operator knows about the Recording with this uid,
// or nil.
func (s *Song) Recording(uid string) *SongRecording {
	at := slices.IndexFunc(s.Status.Recordings, func(r SongRecording) bool { return r.UID == uid })
	if at < 0 {
		return nil
	}
	return &s.Status.Recordings[at]
}

// End returns the frame of the Recording's files at which a take ends, and
// false while nobody knows it. A take without Frames ends where the next take
// of the same Recording begins, or with the Recording. A program that died in
// the middle of a take leaves one like that.
func (s *Song) End(t *Take) (int64, bool) {
	if t.Frames != nil {
		return t.From + *t.Frames, true
	}
	end, known := int64(math.MaxInt64), false
	for _, other := range s.Spec.Takes {
		if other.Recording.UID == t.Recording.UID && other.From > t.From {
			end, known = min(end, other.From), true
		}
	}
	if from := s.Recording(t.Recording.UID); from != nil && from.Frames > 0 {
		end, known = min(end, max(from.Frames, t.From)), true
	}
	return end, known
}
