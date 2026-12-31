use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::json::{is_zero, number};
use crate::{Metadata, Object, Unknown};

/// Music that somebody records in layers. It has no sound itself: each take names a
/// stretch of a Recording.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Song {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: SongSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: SongStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Song {
    const GROUP: &'static str = "recording.liken.sh";
    const KIND: &'static str = "Song";
    const PLURAL: &'static str = "songs";

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

/// What the keys of a screen write, and people with kubectl. Every place in it is a frame
/// at `sampleRate`, and frame 0 is the start of the song. Only `from` and `frames` of a
/// take and `from` of a break count the frames of a Recording's files.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SongSpec {
    /// The Recorder in the same namespace that plays the song and starts its
    /// Recordings. It can't change.
    pub recorder: String,
    /// It can't change, because every place would move.
    pub sample_rate: i64,
    /// The name that a person gave the song.
    #[serde(skip_serializing_if = "is_zero")]
    pub title: String,
    /// It's absent for a song without a tempo.
    #[serde(skip_serializing_if = "is_zero")]
    pub click: Option<Click>,
    /// The tempo that the layers were played to. It counts only while the song has a
    /// layer.
    #[serde(skip_serializing_if = "is_zero")]
    pub grid: Option<Grid>,
    /// The places that the arrows go to.
    #[serde(skip_serializing_if = "is_zero")]
    pub sections: Vec<Section>,
    /// The old name of `sections`, which an object from before the rename still has.
    #[serde(skip_serializing_if = "is_zero")]
    pub flags: Vec<Section>,
    #[serde(skip_serializing_if = "is_zero")]
    pub layers: Vec<Layer>,
    #[serde(skip_serializing_if = "is_zero")]
    pub takes: Vec<Take>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The metronome of a song.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Click {
    /// It counts the clicks, so eighths in 6/8.
    #[serde(serialize_with = "number")]
    pub beats_per_minute: f64,
    pub beats: i64,
    pub unit: i64,
    /// It doesn't reach the count-in.
    pub muted: bool,
    /// 0 is for no count-in. It's always in the JSON, because the API server fills in 1
    /// for a missing one.
    pub count_in_bars: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The tempo that the layers were played to, with beat 1 at the start. Another tempo of
/// the click doesn't change it.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Grid {
    #[serde(serialize_with = "number")]
    pub beats_per_minute: f64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A place in the song.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Section {
    pub letter: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    pub at: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One musical line.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Layer {
    pub id: String,
    pub name: String,
    /// The id of the take that the layer plays. A layer without one, or with one that is
    /// thrown away, is silent.
    #[serde(skip_serializing_if = "is_zero")]
    pub take: String,
    pub muted: bool,
    pub soloed: bool,
    /// Hides the layer with its takes, and changes none of them.
    #[serde(skip_serializing_if = "is_zero")]
    pub deleted: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One attempt at a layer: a stretch of a Recording, and its place in the song.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Take {
    pub id: String,
    /// It counts the takes of a layer from 1. No other take of the layer ever gets it.
    pub number: i64,
    pub layer: String,
    /// The names of tracks of the Recording.
    pub inputs: Vec<String>,
    pub recording: TakeRecording,
    /// The first frame in the files of the Recording, at the rate of that Recording.
    pub from: i64,
    /// It's absent while nobody has written an end.
    #[serde(skip_serializing_if = "is_zero")]
    pub frames: Option<i64>,
    /// The frame of the song at which the take begins. It's negative for a take that
    /// somebody began in the count-in.
    pub at: i64,
    /// The places at which the session lost sound, in their order.
    #[serde(skip_serializing_if = "is_zero")]
    pub breaks: Vec<Break>,
    /// The id of the take that this one replaces a stretch of.
    #[serde(skip_serializing_if = "is_zero")]
    pub over: String,
    /// Hides the take. Its sound stays.
    #[serde(skip_serializing_if = "is_zero")]
    pub thrown_away: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The Recording of a take. The files have the uid in the outbox, also after somebody
/// deleted the Recording and made another one with the same name.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TakeRecording {
    pub name: String,
    pub uid: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A frame of a take's files from which on the take has another place in the song.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Break {
    pub from: i64,
    pub at: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the programs found out about the takes.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SongStatus {
    /// Each Recording that a take names. An entry stays when somebody deletes the
    /// Recording.
    #[serde(skip_serializing_if = "is_zero")]
    pub recordings: Vec<SongRecording>,
    /// The chords that the chord finder heard in the takes. `control` writes them.
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: Vec<TakeChords>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Where the files of a Recording are.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SongRecording {
    pub name: String,
    pub uid: String,
    /// It's absent until the recorder has audio, and the rate is 0 until then.
    #[serde(skip_serializing_if = "is_zero")]
    pub started_at: Option<Timestamp>,
    #[serde(skip_serializing_if = "is_zero")]
    pub sample_rate: i64,
    /// How long each file is. It's 0 until the session is over.
    #[serde(skip_serializing_if = "is_zero")]
    pub frames: i64,
    /// It's absent until the archive has the files. They are in the outbox until then.
    #[serde(skip_serializing_if = "is_zero")]
    pub archive: Option<SongArchive>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The directory of a session in the archive.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SongArchive {
    pub claim_name: String,
    pub directory: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The chords of one take. A take in which nobody played a chord has an entry without
/// any, so nobody looks for them again.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TakeChords {
    pub take: String,
    /// The tracks that the chord finder heard, as one sound.
    pub inputs: Vec<String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: Vec<TakeChord>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A chord with its place in the files of the Recording, as `from` of the take counts it.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct TakeChord {
    /// It's empty where something sounds whose name isn't sure.
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    pub from: i64,
    pub frames: i64,
    #[serde(flatten)]
    pub other: Unknown,
}
