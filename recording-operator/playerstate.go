package main

// What passes between control and the player of a song's layers.
// recorder/PLAYER.md documents it, and the files recorder/testdata/play-* are
// examples.

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	playerIdle      = "idle"
	playerLoading   = "loading"
	playerReady     = "ready"
	playerListening = "listening"
	playerCountIn   = "countIn"
	playerLeadIn    = "leadIn"
	playerTaking    = "taking"
	playerStopped   = "stopped"
	playerFailed    = "failed"

	playListen = "listen"
	playJump   = "jump"
	playTake   = "take"
	playStop   = "stop"
)

// playerLoad is the body of PUT /load.
type playerLoad struct {
	Song       string            `json:"song"`
	Generation int64             `json:"generation"`
	SampleRate int64             `json:"sampleRate"`
	Recordings []playerRecording `json:"recordings"`
	Layers     []playerLayer     `json:"layers"`
}

type playerRecording struct {
	UID        string `json:"uid"`
	SampleRate int64  `json:"sampleRate"`
	Frames     int64  `json:"frames"`
	Directory  string `json:"directory,omitempty"`
}

type playerLayer struct {
	ID     string        `json:"id"`
	Pieces []playerPiece `json:"pieces"`
}

type playerPiece struct {
	Recording string        `json:"recording"`
	Tracks    []playerTrack `json:"tracks"`
	From      int64         `json:"from"`
	Frames    int64         `json:"frames"`
	At        int64         `json:"at"`
}

type playerTrack struct {
	Name  string  `json:"name"`
	Left  float64 `json:"left"`
	Right float64 `json:"right"`
}

// playerMix is the body of PUT /mix.
type playerMix struct {
	Layers map[string]float64 `json:"layers"`
	Click  *playerClick       `json:"click,omitempty"`
}

type playerClick struct {
	BeatsPerMinute float64 `json:"beatsPerMinute"`
	Beats          int     `json:"beats"`
	Unit           int     `json:"unit"`
	Muted          bool    `json:"muted"`
}

// playerCommand is the body of PUT /play. A stop has only Do and Run, and only
// a take has At.
type playerCommand struct {
	Do      string `json:"do"`
	Run     string `json:"run"`
	From    *int64 `json:"from,omitempty"`
	At      *int64 `json:"at,omitempty"`
	BeatOne *int64 `json:"beatOne,omitempty"`
	Silent  string `json:"silent,omitempty"`
}

// playerState is one line of GET /state. Now is the clock of the recorder's
// streams too.
type playerState struct {
	Now        float64         `json:"now"`
	State      string          `json:"state"`
	Message    string          `json:"message,omitempty"`
	Song       string          `json:"song,omitempty"`
	Generation int64           `json:"generation,omitempty"`
	Missing    []playerMissing `json:"missing,omitempty"`
	Run        string          `json:"run,omitempty"`
	At         *int64          `json:"at,omitempty"`
	Anchors    []playerAnchor  `json:"anchors,omitempty"`
	Dropouts   []playerDropout `json:"dropouts,omitempty"`
}

type playerMissing struct {
	Layer   string `json:"layer"`
	Message string `json:"message"`
}

// playerAnchor says that the place At of the song left the return when the
// clock of the inputs was at Position. Doubt is in milliseconds.
type playerAnchor struct {
	At       int64   `json:"at"`
	ID       uint32  `json:"id"`
	Cookie   uint32  `json:"cookie"`
	Position int64   `json:"position"`
	Doubt    float64 `json:"doubt"`
}

// playerDropout is a stretch of the song that nobody heard. An empty Layer
// means all of them and the click.
type playerDropout struct {
	Layer string `json:"layer,omitempty"`
	From  int64  `json:"from"`
	To    int64  `json:"to"`
	Cause string `json:"cause"`
}

// playerWaves is one line of GET /waves. A nil peak is silence.
type playerWaves struct {
	Layer string     `json:"layer"`
	From  int64      `json:"from"`
	Step  int64      `json:"step"`
	Peaks []*float64 `json:"peaks"`
}

func readPlayerState(line []byte) (playerState, error) {
	var state playerState
	return state, json.Unmarshal(line, &state)
}

// filesClock says which frame of a recorder's files belongs to which position
// of PipeWire's clock (recorder/README.md, The clock in the state).
type filesClock struct {
	ID          uint32 `json:"id"`
	Cookie      uint32 `json:"cookie"`
	Position    int64  `json:"position"`
	Nanoseconds int64  `json:"nanoseconds"`
	Frame       int64  `json:"frame"`
	// whole is the moment of the last line before the files missed sound again.
	whole int64
	// since is the moment of the first line that this process heard.
	since int64
}

// placeOf returns the place in the song of a frame of the files, and false when
// the two clocks can't be compared. late is the round trip of the Recorder.
func (a playerAnchor) placeOf(frame int64, files filesClock, fileRate, songRate int64, late time.Duration) (int64, bool) {
	if a.ID != files.ID || a.Cookie != files.Cookie || fileRate <= 0 {
		return 0, false
	}
	after := float64(frame-files.Frame-(a.Position-files.Position)) - late.Seconds()*float64(fileRate)
	return a.At + int64(math.RoundToEven(after*float64(songRate)/float64(fileRate))), true
}

// frameOf is the other direction: the frame of the files that has the sound of
// a place in the song.
func (a playerAnchor) frameOf(place int64, files filesClock, fileRate, songRate int64, late time.Duration) (int64, bool) {
	if a.ID != files.ID || a.Cookie != files.Cookie || songRate <= 0 {
		return 0, false
	}
	after := (float64(place-a.At)/float64(songRate) + late.Seconds()) * float64(fileRate)
	return files.Frame + a.Position - files.Position + int64(math.RoundToEven(after)), true
}

// loadOf returns what the player loads for a song. frames has the length of the
// files of a session that is still being recorded, by its uid. mounted is the
// claim of the archive that the player's pod mounts, and sides says how loud a
// track of a take is on each side.
func loadOf(song *recording.Song, frames map[string]int64, mounted string, sides func(take *recording.Take, name string) (left, right float64)) playerLoad {
	load := playerLoad{Song: song.Metadata.UID, Generation: song.Metadata.Generation, SampleRate: song.Spec.SampleRate, Recordings: []playerRecording{}, Layers: []playerLayer{}}
	for _, layer := range song.Spec.Layers {
		held := playerLayer{ID: layer.ID, Pieces: []playerPiece{}}
		for _, piece := range song.Pieces(layer) {
			if piece.Open || piece.Frames <= 0 {
				continue
			}
			from := piece.Take.Recording
			next := playerPiece{Recording: from.UID, From: piece.From, Frames: piece.Frames, At: piece.At, Tracks: []playerTrack{}}
			for _, name := range piece.Take.Inputs {
				left, right := sides(piece.Take, name)
				next.Tracks = append(next.Tracks, playerTrack{Name: name, Left: left, Right: right})
			}
			held.Pieces = append(held.Pieces, next)
			if !slices.ContainsFunc(load.Recordings, func(r playerRecording) bool { return r.UID == from.UID }) {
				load.Recordings = append(load.Recordings, recordingOf(song, from.UID, frames[from.UID], mounted))
			}
		}
		load.Layers = append(load.Layers, held)
	}
	return load
}

func recordingOf(song *recording.Song, uid string, frames int64, mounted string) playerRecording {
	held := playerRecording{UID: uid, SampleRate: song.Spec.SampleRate, Frames: frames}
	known := song.Recording(uid)
	if known == nil {
		return held
	}
	if known.SampleRate > 0 {
		held.SampleRate = known.SampleRate
	}
	held.Frames = max(held.Frames, known.Frames)
	if known.Archive != nil && known.Archive.ClaimName == mounted {
		held.Directory = known.Archive.Directory
	}
	return held
}
