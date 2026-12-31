//! The condition types of the operator and their reasons, as far as the page reads them. The
//! manual of `recording-operator` explains them.

pub const CAPTURING: &str = "Capturing";
pub const ARCHIVED: &str = "Archived";
pub const TUNER_READY: &str = "TunerReady";
pub const PLAY_ALONG_READY: &str = "PlayAlongReady";
pub const PLAY_ALONG_CAPTURED: &str = "PlayAlongCaptured";

pub const SOURCE_MUTED: &str = "SourceMuted";
pub const SOURCE_VOLUME_NOT_UNITY: &str = "SourceVolumeNotUnity";
pub const SOURCE_HELD_BY_RECORDING: &str = "SourceHeldByRecording";
pub const NOTHING_RECORDED: &str = "NothingRecorded";
pub const OUTBOX_MISSING: &str = "OutboxMissing";

/// Says whether a reason is part of every session, or of one that waits its turn.
pub fn is_ordinary(reason: &str) -> bool {
    matches!(
        reason,
        "Disarmed"
            | "TimeLimitReached"
            | SOURCE_HELD_BY_RECORDING
            | "RecorderStarting"
            | "RecorderStopping"
            | "MarkersChanged"
            | "Copying"
            | "Discarding"
            | "Connecting"
            | "Stopped"
            | "NoScreen"
            | "ScreenStarting"
            | "ListenerStarting"
            | "NoPorts"
            | "NoSource"
            | "TunerStarting"
            | "SplitterStarting"
            | "PlayerStarting"
            | "ConductorStarting"
            | "ChordsStarting"
    )
}

/// Says whether a new Recording starts with a reason. Nothing has happened then.
pub fn is_unannounced(reason: &str) -> bool {
    matches!(
        reason,
        "SessionActive" | "NoAudioYet" | "NotesPending" | "SongPending" | "ChordsPending"
    )
}
