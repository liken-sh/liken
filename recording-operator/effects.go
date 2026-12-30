package main

// What a key can ask for. The pages only decide, so each effect is plain data,
// and another part of control carries it out in the order of the list. The
// player's own bodies are effects too: playerLoad, playerMix, and playerCommand.
//
// The player forgets the load and the mix when it starts again, so whoever
// sends them keeps the last ones for a new connection. A command is sent once.

import (
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

type effect any

// pressRoom is the space bar on the live view. It starts or ends a session, as
// presser.act does.
type pressRoom struct{}

// flipPart takes a part out of the song that somebody plays along to, or brings
// it back.
type flipPart struct{ Name string }

// muteInputs is a command to one Mixer. Muted is the state that somebody wants.
type muteInputs struct {
	Mixer string
	// Inputs are the keys of status.commands.mute.
	Inputs []string
	Muted  bool
}

// writeClock changes fields of the Recorder's spec.clock. A nil value takes the
// field away. It is written when nothing else changed the clock for the time of
// Quiet.
type writeClock struct {
	Fields map[string]any
	Quiet  time.Duration
}

// writeSequencer changes fields of the spec of a Sequencer.
type writeSequencer struct {
	Name, UID string
	Fields    map[string]any
}

// startRecording asks for a Recording that saves the room for a Song. It counts
// only until Until, because nobody expects it later. pages.recordingFailed takes
// a failure.
type startRecording struct {
	Name, Song string
	Until      time.Time
}

// stopRecording ends a Recording. The UID keeps it from ending another one with
// the same name.
type stopRecording struct{ Name, UID string }

// unloadPlayer closes the song in the player, because somebody left it.
type unloadPlayer struct{}

// writeSong changes a Song, or creates it. Only one is under way at a time. The
// next one comes after songAnswer.
type writeSong struct {
	ID int64
	// Create is the whole Song when it doesn't exist yet. Change is nil then.
	Create *recording.Song

	// Change can be made again on a newer version of the Song, after a write
	// that had a conflict. UID keeps it from another Song with the same name.
	Name, UID string
	Change    func(*recording.SongSpec)

	// Until is when the change is of no use any more. It is zero for a take,
	// which is sent until it lands.
	Until time.Time
}

// songAnswer is what became of a writeSong. Song is the object that the API
// server returned, and nil after a failure.
type songAnswer struct {
	ID   int64
	Song *recording.Song
	// Gone means that the Song doesn't exist.
	Gone bool
	// Complaint is what the screen says about a failure.
	Complaint string
}
