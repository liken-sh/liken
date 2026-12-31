package main

// The condition types and their reasons. A condition's reason is also
// the reason of the Event that its transition posts. People match both in
// kubectl and in scripts, so a changed name is a changed API.

const (
	conditionCapturing  = "Capturing"
	conditionContinuous = "Continuous"
	conditionArchived   = "Archived"

	// conditionNotesCaptured is only on a Recording whose Studio has
	// instruments.
	conditionNotesCaptured = "NotesCaptured"

	// conditionScreenReady is the condition of a Recorder.
	conditionScreenReady = "ScreenReady"

	// conditionLiveReady is only on a Recorder that has a live screen.
	conditionLiveReady = "LiveReady"

	// conditionTunerReady is only on a Recorder that has a tuner.
	conditionTunerReady = "TunerReady"

	// conditionChordsReady is only on a Recorder with inputs for a chord finder.
	conditionChordsReady = "ChordsReady"

	// conditionPlayAlongReady is only on a Recorder that takes parts out of a
	// song.
	conditionPlayAlongReady = "PlayAlongReady"

	// conditionLayersReady is only on a Recorder that plays the layers of a
	// Song.
	conditionLayersReady = "LayersReady"

	// conditionPadsReady is only on a Recorder whose pads do what keys do.
	conditionPadsReady = "PadsReady"

	// conditionPlayAlongCaptured is only on a Recording that saves the song
	// with it.
	conditionPlayAlongCaptured = "PlayAlongCaptured"

	// conditionPodsCaptured is only on a Recording that saves the notes of
	// Sequencers. Like PlayAlongCaptured, it changes nothing else.
	conditionPodsCaptured = "PodsCaptured"

	// conditionChordsSaved is only on a Recording with spec.chords. Like PlayAlongCaptured,
	// it changes nothing else.
	conditionChordsSaved = "ChordsSaved"

	// conditionClockReady is only on a Recorder that can send a MidiClock.
	conditionClockReady = "ClockReady"
)

// The reasons of Capturing. The recorder's own reasons, such as
// SignalLost, pass through unchanged. recorder/README.md lists them.
const (
	reasonSavingAudio = "SavingAudio"
	reasonDisarmed    = "Disarmed"

	reasonTimeLimitReached = "TimeLimitReached"

	// The session waits, and nothing has been created for it.
	reasonTimeZoneUnknown       = "TimeZoneUnknown"
	reasonStudioKindMissing     = "StudioKindMissing"
	reasonStudioNotFound        = "StudioNotFound"
	reasonStudioNotReady        = "StudioNotReady"
	reasonChannelNotFound       = "ChannelNotFound"
	reasonNoChannels            = "NoChannels"
	reasonSeveralSources        = "SeveralSources"
	reasonSourceNotFound        = "SourceNotFound"
	reasonSourceMuted           = "SourceMuted"
	reasonSourceVolumeNotUnity  = "SourceVolumeNotUnity"
	reasonSourceHeldByRecording = "SourceHeldByRecording"
	reasonNameTaken             = "NameTaken"
	reasonCreateRefused         = "CreateRefused"

	// The recorder's pod exists, and no recorder answers in it yet.
	reasonUnschedulable       = "Unschedulable"
	reasonDeviceMismatch      = "DeviceMismatch"
	reasonRecorderStarting    = "RecorderStarting"
	reasonContainerWaiting    = "ContainerWaiting"
	reasonRecorderRestarting  = "RecorderRestarting"
	reasonRecorderEnded       = "RecorderEnded"
	reasonRecorderStopping    = "RecorderStopping"
	reasonRecorderUnreachable = "RecorderUnreachable"
)

// The reasons of Continuous.
const (
	reasonNoAudioYet      = "NoAudioYet"
	reasonNoGaps          = "NoGaps"
	reasonGapsRecorded    = "GapsRecorded"
	reasonNothingRecorded = "NothingRecorded"
)

// The reasons of NotesCaptured, beside the recorder's own.
const (
	reasonNotesPending  = "NotesPending"
	reasonSavingNotes   = "SavingNotes"
	reasonNoPorts       = "NoPorts"
	reasonPortsMissing  = "PortsMissing"
	reasonPortsNotReady = "PortsNotReady"
	reasonNotesLost     = "NotesLost"
)

// The reasons of Archived, beside the ones that it shares with the other
// two. The reasons in the report of an archive Job, such as CopyFailed,
// pass through unchanged.
const (
	reasonSessionActive  = "SessionActive"
	reasonFilesVerified  = "FilesVerified"
	reasonMarkersChanged = "MarkersChanged"
	reasonCopying        = "Copying"
	reasonDiscarding     = "Discarding"
	reasonSessionRefused = "SessionRefused"
	reasonJobFailed      = "JobFailed"
	reasonOutboxMissing  = "OutboxMissing"

	// reasonMissing is also a reason of the recorder.
	reasonMissing = "Missing"

	// reasonEarlierAudioMissing is also a reason of Continuous.
	reasonEarlierAudioMissing = "EarlierAudioMissing"
)

// The reasons of ScreenReady, the condition of a Recorder, beside
// Unschedulable, ContainerWaiting, CreateRefused, and NameTaken.
const (
	reasonNoScreen           = "NoScreen"
	reasonScreenReady        = "Ready"
	reasonScreenStarting     = "ScreenStarting"
	reasonScreenImageUnknown = "ScreenImageUnknown"
)

// The reasons of LiveReady, beside NoPorts, PortsMissing, and the ones that
// it shares with ScreenReady.
const (
	reasonLiveReady        = "LiveReady"
	reasonListenerStarting = "ListenerStarting"
	reasonAccessMissing    = "AccessMissing"
	// reasonNoFreeCable is also the reason of a Sequencer in midi-operator.
	reasonNoFreeCable = "NoFreeCable"
	// sequencerStarting is another reason of a Sequencer there.
	sequencerStarting = "Starting"
	// reasonSequencerStarting is what LiveReady says about such a Sequencer.
	reasonSequencerStarting = "SequencerStarting"
)

// The reasons of PadsReady, beside NoPorts, PortsMissing, ListenerStarting, and
// the ones that it shares with ScreenReady.
const (
	reasonPadsReady     = "PadsReady"
	reasonPortNotFound  = "PortNotFound"
	reasonPortAmbiguous = "PortAmbiguous"
)

// The reasons of TunerReady, beside StudioNotReady, NoPlayback, PlaybackNotFound,
// PlaybackNotReady, SourceNotReady, and the ones that it shares with ScreenReady.
const (
	reasonTunerReady       = "TunerReady"
	reasonTunerStarting    = "TunerStarting"
	reasonTunerUnreachable = "TunerUnreachable"
	reasonNoSource         = "NoSource"
	// reasonPlaybackOnAnotherNode is about a playback on another machine than the audio interface.
	reasonPlaybackOnAnotherNode = "PlaybackOnAnotherNode"
)

// The reasons of TunerReady and ChordsReady for a name in their inputs.
const (
	reasonInputNotFound    = "InputNotFound"
	reasonInputNotRecorded = "InputNotRecorded"
)

// The reasons of ChordsReady, beside AccessMissing and the ones that it shares
// with TunerReady.
const (
	reasonChordsReady       = "ChordsReady"
	reasonChordsStarting    = "ChordsStarting"
	reasonChordsUnreachable = "ChordsUnreachable"
)

// The reasons of PlayAlongReady, beside AccessMissing and the ones that it shares
// with ScreenReady and Capturing.
const (
	reasonPlayAlongReady       = "PlayAlongReady"
	reasonBackingTrackNotFound = "BackingTrackNotFound"
	reasonBackingTrackNotReady = "BackingTrackNotReady"
	reasonNoPlayback           = "NoPlayback"
	reasonPlaybackNotFound     = "PlaybackNotFound"
	reasonPlaybackNotReady     = "PlaybackNotReady"
	reasonSourceNotReady       = "SourceNotReady"
	reasonSplitterImageUnknown = "SplitterImageUnknown"
	reasonSplitterStarting     = "SplitterStarting"
	reasonSplitterUnreachable  = "SplitterUnreachable"
	reasonSplitterFailed       = "SplitterFailed"
)

// The reasons of LayersReady, beside AccessMissing, OutboxMissing,
// OutboxNotShared, and the ones that it shares with PlayAlongReady.
const (
	reasonLayersReady       = "LayersReady"
	reasonClocksDiffer      = "ClocksDiffer"
	reasonSongKindMissing   = "SongKindMissing"
	reasonArchiveMissing    = "ArchiveMissing"
	reasonArchiveNotShared  = "ArchiveNotShared"
	reasonPlayerStarting    = "PlayerStarting"
	reasonPlayerUnreachable = "PlayerUnreachable"
	reasonPlayerFailed      = "PlayerFailed"
)

// The reasons of PlayAlongCaptured, beside the recorder's own and the ones
// that it shares with Capturing and Archived.
const (
	reasonSongPending      = "SongPending"
	reasonSavingSong       = "SavingSong"
	reasonSplitterNotReady = "SplitterNotReady"
	reasonOutboxNotShared  = "OutboxNotShared"
)

// The reasons of PodsCaptured, beside the recorder's own and the ones that it shares
// with NotesCaptured and PlayAlongCaptured.
const (
	reasonSequencersPending = "SequencersPending"
	reasonSavingSequencers  = "SavingSequencers"
	reasonConductorNotReady = "ConductorNotReady"
	reasonStatusLost        = "StatusLost"
)

// The reasons of ChordsSaved, beside InputNotRecorded, NothingRecorded, the ones of a Job in Archived, and the
// ones of chords.yaml in a report (chordfile.go).
const (
	reasonChordsPending = "ChordsPending"
	reasonNamingChords  = "NamingChords"
	reasonChordsSaved   = "ChordsSaved"
	// reasonSessionFileMissing is about the ConfigMap of the archive's Job.
	reasonSessionFileMissing = "SessionFileMissing"
)

// The reasons of ClockReady, beside AccessMissing and the ones that it shares with
// LayersReady.
const (
	reasonClockReady           = "ClockReady"
	reasonMidiClockKindMissing = "MidiClockKindMissing"
	reasonMidiClockNotFound    = "MidiClockNotFound"
	reasonMidiClockNotReady    = "MidiClockNotReady"
	reasonClockOnAnotherNode   = "ClockOnAnotherNode"
	reasonClockSentElsewhere   = "ClockSentElsewhere"
	reasonControlImageUnknown  = "ControlImageUnknown"
	reasonConductorStarting    = "ConductorStarting"
	reasonConductorUnreachable = "ConductorUnreachable"
)

// The reasons of status.clock, beside the conductor's own in
// recorder/CONDUCTOR.md.
const (
	reasonStartExpired       = "StartExpired"
	reasonStartTooEarly      = "StartTooEarly"
	reasonStartRefused       = "StartRefused"
	reasonConductorRestarted = "ConductorRestarted"
)

// The reasons of Events that no condition's transition posts.
const (
	eventRecorderCreated = "RecorderCreated"
	eventOutboxLow       = "OutboxLow"
	eventOutboxSlow      = "OutboxSlow"
	eventUnreadable      = "Unreadable"
)

// unanswered has the reasons of Capturing for a session that has its
// snapshot and whose recorder doesn't run or hasn't answered. They say
// nothing about a recorder that runs.
var unanswered = map[string]bool{
	reasonSourceHeldByRecording: true, reasonNameTaken: true, reasonCreateRefused: true, reasonUnschedulable: true,
	reasonDeviceMismatch: true, reasonRecorderStarting: true, reasonContainerWaiting: true, reasonRecorderRestarting: true,
	reasonRecorderEnded: true, reasonRecorderStopping: true,
}

// ordinary has the reasons that are part of every session, or of one that
// waits its turn. The Event of a condition that is False for one of them
// is Normal and not a Warning.
var ordinary = map[string]bool{
	reasonDisarmed: true, reasonTimeLimitReached: true, reasonSourceHeldByRecording: true, reasonRecorderStarting: true,
	reasonRecorderStopping: true, reasonMarkersChanged: true, reasonCopying: true, reasonDiscarding: true,
	"Connecting": true, "Stopped": true,
	reasonNoScreen: true, reasonScreenStarting: true, reasonListenerStarting: true, reasonNoPorts: true, reasonNoSource: true,
	reasonTunerStarting: true, reasonSplitterStarting: true, reasonPlayerStarting: true,
	reasonConductorStarting: true, reasonChordsStarting: true,
}

// unannounced has the reasons that a new Recording starts with. They say
// that nothing has happened, so they post no Event.
var unannounced = map[string]bool{reasonSessionActive: true, reasonNoAudioYet: true, reasonNotesPending: true, reasonSongPending: true, reasonChordsPending: true}
