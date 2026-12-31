use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::json::is_zero;
use crate::{Chords, Condition, Metadata, Object, Snapshot, Tempo, Unknown};

/// One session of a Studio.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Recording {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: RecordingSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: RecordingStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Recording {
    const GROUP: &'static str = "recording.liken.sh";
    const KIND: &'static str = "Recording";
    const PLURAL: &'static str = "recordings";

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

impl Recording {
    /// Says whether a person wants the session to go on. Deleting a Recording ends its
    /// session as setting `armed` to false does.
    pub fn armed(&self) -> bool {
        self.spec.armed != Some(false) && self.metadata.deletion_timestamp.is_none()
    }

    /// Says whether the session should be recording. The operator ends one that reached
    /// its `maxDuration`, and such a Recording stays armed. A session that has an end
    /// never starts again.
    pub fn active(&self) -> bool {
        self.armed() && self.status.ended_at.is_none()
    }
}

/// What a person asks for. After the Recording is created, only `armed`, `markers`, and
/// `maxDuration` can change.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecordingSpec {
    pub studio: String,
    /// It's true while the session lasts. The API server fills in the default, true.
    #[serde(skip_serializing_if = "is_zero")]
    pub armed: Option<bool>,
    #[serde(skip_serializing_if = "is_zero")]
    pub channels: Channels,
    pub outbox: Volume,
    pub archive: Volume,
    /// An IANA name. Empty means UTC.
    #[serde(skip_serializing_if = "is_zero")]
    pub time_zone: String,
    /// A duration as Go writes it, such as 12h.
    #[serde(skip_serializing_if = "is_zero")]
    pub max_duration: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub markers: Vec<Marker>,
    #[serde(skip_serializing_if = "is_zero")]
    pub play_along: Option<BackingOf>,
    /// The Song that the session records takes for. It's empty for every other session.
    #[serde(skip_serializing_if = "is_zero")]
    pub song: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub clock: Option<ClockOf>,
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: Option<Chords>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Selects channels and groups of the Studio by name.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Channels {
    #[serde(skip_serializing_if = "is_zero")]
    pub include: Vec<String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub exclude: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A PersistentVolumeClaim in the Recording's namespace.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Volume {
    pub claim_name: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Names a moment of the session.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Marker {
    pub time: Timestamp,
    pub label: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Whose backing track a session saves.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BackingOf {
    /// A Recorder in the same namespace, whose splitter plays the song.
    pub recorder: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Whose clock a session belongs to.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ClockOf {
    /// A Recorder in the same namespace.
    pub recorder: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The conditions in one word. A text of a newer operator stays as it is.
pub type Phase = String;

/// What the operator knows about the session.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecordingStatus {
    #[serde(skip_serializing_if = "is_zero")]
    pub phase: Phase,
    /// The time of the first sample. It's absent until there is audio.
    #[serde(skip_serializing_if = "is_zero")]
    pub started_at: Option<Timestamp>,
    /// When the operator found that the session had ended.
    #[serde(skip_serializing_if = "is_zero")]
    pub ended_at: Option<Timestamp>,
    /// The gaps that the recorder has filled with silence. It's absent until there is
    /// audio.
    #[serde(skip_serializing_if = "is_zero")]
    pub gaps: Option<i64>,
    /// How long each track is, as Go writes a duration.
    #[serde(skip_serializing_if = "is_zero")]
    pub length: String,
    /// The rate of the files in Hz. It's 0 until there is audio.
    #[serde(skip_serializing_if = "is_zero")]
    pub sample_rate: i64,
    /// How long each file is. It's 0 until the session ends.
    #[serde(skip_serializing_if = "is_zero")]
    pub frames: i64,
    /// The beats at which the tempo of the clock changed, in the order of their frames.
    #[serde(skip_serializing_if = "is_zero")]
    pub tempo: Vec<TempoChange>,
    #[serde(skip_serializing_if = "is_zero")]
    pub snapshot: Option<Snapshot>,
    /// How far the recorder got: `Created`, then `Started`. It's empty before the first
    /// pod exists, and again after a pod that is gone and never ran.
    #[serde(skip_serializing_if = "is_zero")]
    pub recorder: String,
    /// Where the recorder serves its state and its levels, as ip:port.
    #[serde(skip_serializing_if = "is_zero")]
    pub recorder_address: String,
    /// The requests of the MIDI ports that this recorder has, as in the snapshot. A
    /// recorder that starts while a keyboard is unplugged doesn't have its port.
    #[serde(skip_serializing_if = "is_zero")]
    pub recorder_ports: Vec<String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub archive: Archive,
    #[serde(skip_serializing_if = "is_zero")]
    pub play_along: Backing,
    #[serde(skip_serializing_if = "is_zero")]
    pub pods: PodNotes,
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: SavedChords,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A beat of the clock from which on the session has a tempo. The first one is the first
/// bar that begins in the session's files. Each of the others is a start of the clock, a
/// beat with another tempo or meter, or a beat of the same tempo from which on the bars
/// are at another place in the files.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TempoChange {
    /// The frame of the files with that beat.
    pub frame: i64,
    #[serde(flatten)]
    pub tempo: Tempo,
    /// The `startAt` that started the clock.
    pub start_at: String,
    /// The bars since that start, where 0 is the count-in.
    pub bar: i64,
    /// The beat of the bar, from 1.
    pub beat: i64,
    /// Where the clock stopped, with no beat at it or later. Only the last entry of a
    /// start has it.
    #[serde(skip_serializing_if = "is_zero")]
    pub end_frame: Option<i64>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The progress of the Jobs that move the session out of the outbox.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Archive {
    /// The session's path in the archive claim.
    #[serde(skip_serializing_if = "is_zero")]
    pub directory: String,
    /// The hash of the markers in the archive. While it's empty, no Job has succeeded.
    #[serde(skip_serializing_if = "is_zero")]
    pub markers: String,
    /// The UID of the last Job whose result is here.
    #[serde(skip_serializing_if = "is_zero")]
    pub job: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub failure: Option<Failure>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The last failed Job.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Failure {
    /// The recorder's command that the Job ran.
    pub command: String,
    pub reason: String,
    pub message: String,
    /// The number of Jobs that failed in a row.
    pub attempts: i64,
    /// When the next Job starts. It's absent for a failure that a person has to fix
    /// first.
    #[serde(skip_serializing_if = "is_zero")]
    pub retry_at: Option<Timestamp>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// How it goes with a recorder that saves something else than the tracks of the
/// session. Its unknown fields are in the type that has it.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SecondRecorder {
    /// As the field of the same name in [`RecordingStatus`].
    #[serde(skip_serializing_if = "is_zero")]
    pub recorder: String,
    /// The time of the first sample. The files begin at the same sample as the session's.
    #[serde(skip_serializing_if = "is_zero")]
    pub started_at: Option<Timestamp>,
    #[serde(skip_serializing_if = "is_zero")]
    pub archive: Archive,
}

/// How the recording of the backing track is going.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Backing {
    /// Which parts nobody heard, from each time on. The first entry is from the start of
    /// the session.
    #[serde(skip_serializing_if = "is_zero")]
    pub without: Vec<Without>,
    #[serde(flatten)]
    pub second: SecondRecorder,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A choice of the parts that nobody hears.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Without {
    pub time: Timestamp,
    pub parts: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// How it goes with the notes of the Sequencers that a session saves.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PodNotes {
    /// The Sequencers that its recorder listens to. They are chosen once.
    #[serde(skip_serializing_if = "is_zero")]
    pub sequencers: Vec<String>,
    /// The conductor's claim for the Sink, which the pod uses too.
    #[serde(skip_serializing_if = "is_zero")]
    pub resource_claim_name: String,
    #[serde(flatten)]
    pub second: SecondRecorder,
    #[serde(flatten)]
    pub other: Unknown,
}

/// How it goes with the file of the chords.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SavedChords {
    /// Its path in the archive claim. It's empty until the archive has it.
    #[serde(skip_serializing_if = "is_zero")]
    pub file: String,
    /// The name of the net that named the chords.
    #[serde(skip_serializing_if = "is_zero")]
    pub model: String,
    /// The UID of the last Job whose result is here.
    #[serde(skip_serializing_if = "is_zero")]
    pub job: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub failure: Option<Failure>,
    #[serde(flatten)]
    pub other: Unknown,
}
