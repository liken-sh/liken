package main

// What the pages know. control collects it before each key and each line of the
// screen. Nothing in the pages asks for more, so they never wait.

import (
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// facts is what is true at one moment, as far as control knows.
type facts struct {
	now time.Time
	// began is the zero of the times in a line.
	began time.Time
	// recorder is nil when it doesn't exist.
	recorder *recording.Recorder
	inputs   []inputRow

	// songs has every Song of the Recorder. noSongs means that there is no such
	// kind in the cluster, or that nobody may read it.
	songs   []recording.Song
	noSongs bool
	// sessions has the sessions that a person can open (openSessions).
	sessions []recording.Recording
	// sounds has, by the UID of a session, where each of its tracks has sound.
	// A session is missing until somebody knows, and noSounds says why when nobody
	// can find it out.
	sounds   map[string]map[string]soundSpan
	noSounds string
	// soundDelay is how many frames after its note a Sequencer sounds in the session
	// that is open. It is 0 when nobody knows.
	soundDelay int64
	// chordTracks has the tracks of spec.chords.inputs, and hearing the takes of the open song
	// whose chords the chord finder is about to find.
	chordTracks map[string]bool
	hearing     map[string]bool

	room savedRoom
	// sampleRate is the rate of the inputs, and of a new song.
	sampleRate int64
	// mounted is the claim of the archive that the player reads.
	mounted string

	// levels has the highest levels since the last time that they were here, and
	// levelsAt is when they came.
	levels   []heardLevel
	levelsAt time.Time
	// pitches has the notes of the tuner in hertz, by the track.
	pitches map[string]float64

	// player is the last line of the player, and playerAt when it came. It is
	// nil without a connection, and noPlayer says why when that takes long.
	player   *playerState
	playerAt time.Time
	noPlayer string

	// unwritten says why a take of the open song isn't in its Song yet.
	unwritten string

	// parts has the name of each part of a song that somebody plays along to, by
	// its key.
	parts map[uint16]string

	// song is the way in which people hear the song that they play along to, and
	// splits is true while the splitter has such a song.
	song   songSwitch
	splits bool
	// layersAt is where people hear the layers of a song and the click.
	layersAt playbackInputs

	// clock is what the Sequencers of the room follow.
	clock clockFacts
	// played returns the notes of the keyboards in the last seconds. It is nil without a
	// keyboard.
	played func() []playedKey
	// chords has what somebody hears on each input of spec.chords.inputs, in that order
	// (chordfeed.go).
	chords heardChords

	// keyboardLost means that there is no keyboard, and keyboard counts the times
	// that one was found.
	keyboardLost bool
	keyboard     int64

	// padsLost means that no pad does what its key does, and dark that the screen is
	// black.
	padsLost, dark bool

	// pressing is true while the result of the space bar on the live view isn't
	// there yet.
	pressing bool
}

// savedRoom is what is being saved.
type savedRoom struct {
	// state is the one of the picture, such as stateRecording.
	state string
	// blocked means that no session can start now.
	blocked bool
	// shown is the session on the screen, and nil when there is none.
	shown *recording.Recording
	// saved is what the recorder of that session said last, and nil when that is
	// too old.
	saved *recorderState
}

// soundSpan is from the first to the last second with sound in a track, in frames.
// The sound itself begins at heard, somewhere in that first second.
type soundSpan struct{ from, to, heard int64 }

// keepsFor reports whether the room is being saved for a Song, or will be in a
// moment.
func (r savedRoom) keepsFor(song string) bool {
	return r.shown != nil && r.shown.Active() && r.shown.Spec.Song != "" && r.shown.Spec.Song == song
}

// free reports whether a new session can start.
func (r savedRoom) free() bool { return !r.blocked && !r.records() }

// records reports whether a session is active, also when its recorder is away.
func (r savedRoom) records() bool { return r.shown != nil && r.shown.Active() }

// clock returns the recorder's clock while it saves audio.
func (r savedRoom) clock() *filesClock {
	if r.saved == nil || !r.saved.Capturing || r.state != stateRecording {
		return nil
	}
	return r.saved.Clock
}

// late returns the round trip of the Recorder, and false when nobody has
// measured it.
func (f facts) late() (time.Duration, bool) {
	if f.recorder == nil || f.recorder.Spec.PlaysLayers() == nil {
		return 0, false
	}
	return f.recorder.Spec.PlaysLayers().Late()
}

// layers reports whether the Recorder records songs in layers.
func (f facts) layers() bool { return f.asksForLayers() && !f.noSongs }

func (f facts) asksForLayers() bool {
	return f.recorder != nil && f.recorder.Spec.PlaysLayers() != nil
}

// levelsKnown reports whether anybody measures the inputs now.
func (f facts) levelsKnown() bool {
	return len(f.levels) > 0 && f.now.Sub(f.levelsAt) <= levelsContact
}

// row returns the row with a name, or nil.
func (f facts) row(name string) *inputRow {
	at := slices.IndexFunc(f.inputs, func(r inputRow) bool { return r.name == name })
	if at < 0 {
		return nil
	}
	return &f.inputs[at]
}

// tracksOfRows returns the tracks of some rows, in the order of the rows.
func (f facts) tracksOfRows(names []string) []string {
	var tracks []string
	for _, row := range f.inputs {
		if slices.Contains(names, row.name) {
			tracks = append(tracks, row.names()...)
		}
	}
	return tracks
}

// inputOf returns the name that a layer with these tracks gets, such as guitar,
// or guitar + vocal for a layer with both.
func (f facts) inputOf(tracks []string) string {
	var names []string
	for _, track := range tracks {
		name := track
		if at := slices.IndexFunc(f.inputs, func(r inputRow) bool { return r.has(track) }); at >= 0 {
			name = f.inputs[at].name
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return strings.Join(names, " + ")
}

// printOf returns the small print of a layer with these tracks. A track that the
// Studio doesn't have any more has no number.
func (f facts) printOf(tracks []string) string {
	var found inputRow
	for _, name := range tracks {
		for _, row := range f.inputs {
			for _, track := range row.tracks {
				if track.name == name {
					found.tracks = append(found.tracks, track)
				}
			}
		}
	}
	if len(found.tracks) == 0 {
		return ""
	}
	return found.print()
}

// date returns the day of a moment as the page writes it.
func (f facts) date(at time.Time) string {
	where := time.UTC
	if f.recorder != nil {
		if found, err := zone(f.recorder.Spec.TimeZone); err == nil {
			where = found
		}
	}
	return at.In(where).Format("2 January")
}
