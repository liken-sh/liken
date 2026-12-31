//! What passes between `control` and the player of a song's layers. `recorder/PLAYER.md`
//! documents it, and the files `recorder/testdata/play-*` are examples.

use std::collections::BTreeMap;

use recording::{Song, Take, number};
use serde::{Deserialize, Serialize};

use crate::numbers::{even, real};
use crate::song::{pieces, recording_in};
use crate::time::Span;

/// The body of `PUT /load`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Load {
    pub song: String,
    pub generation: i64,
    pub sample_rate: i64,
    pub recordings: Vec<LoadedRecording>,
    pub layers: Vec<LoadedLayer>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoadedRecording {
    pub uid: String,
    pub sample_rate: i64,
    pub frames: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub directory: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct LoadedLayer {
    pub id: String,
    pub pieces: Vec<LoadedPiece>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct LoadedPiece {
    pub recording: String,
    pub tracks: Vec<LoadedTrack>,
    pub from: i64,
    pub frames: i64,
    pub at: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct LoadedTrack {
    pub name: String,
    #[serde(serialize_with = "number")]
    pub left: f64,
    #[serde(serialize_with = "number")]
    pub right: f64,
}

/// The body of `PUT /mix`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Mix {
    /// How loud each layer is: 1, or 0 for one that nobody hears.
    pub layers: BTreeMap<String, u8>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub click: Option<MixedClick>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MixedClick {
    #[serde(serialize_with = "number")]
    pub beats_per_minute: f64,
    pub beats: i64,
    pub unit: i64,
    pub muted: bool,
}

/// What a [`Command`] asks for.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Do {
    Listen,
    Jump,
    Take,
    Stop,
}

/// The body of `PUT /play`. A stop has only `do` and `run`, and only a take has `at`.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Command {
    pub r#do: Do,
    pub run: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub from: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub at: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub beat_one: Option<i64>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub silent: String,
}

impl Command {
    pub fn stop(run: &str) -> Self {
        Self {
            r#do: Do::Stop,
            run: run.to_owned(),
            from: None,
            at: None,
            beat_one: None,
            silent: String::new(),
        }
    }
}

/// What the player does.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Doing {
    Idle,
    Loading,
    Ready,
    Listening,
    CountIn,
    LeadIn,
    Taking,
    Stopped,
    Failed,
    /// A player that is newer than this program can do more.
    #[default]
    #[serde(other)]
    Other,
}

/// One line of `GET /state`.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Said {
    /// In milliseconds, on the clock that the recorder's streams have too.
    pub now: f64,
    pub state: Doing,
    pub message: String,
    pub song: String,
    pub generation: i64,
    pub missing: Vec<Missing>,
    pub run: String,
    pub at: Option<i64>,
    pub anchors: Vec<Anchor>,
    pub dropouts: Vec<Dropout>,
}

impl Said {
    /// Whether a run plays.
    pub fn plays(&self) -> bool {
        matches!(
            self.state,
            Doing::Listening | Doing::CountIn | Doing::LeadIn | Doing::Taking
        )
    }
}

/// A layer whose files the player can't find.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Missing {
    pub layer: String,
    pub message: String,
}

/// Says that the place `at` of the song left the return when the clock of the inputs was at
/// `position`. `doubt` is in milliseconds.
#[derive(Clone, Copy, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Anchor {
    pub at: i64,
    pub id: u32,
    pub cookie: u32,
    pub position: i64,
    pub doubt: f64,
}

/// A stretch of the song that nobody heard. An empty `layer` means all of them and the
/// click.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Dropout {
    pub layer: String,
    pub from: i64,
    pub to: i64,
    pub cause: String,
}

/// Says which frame of a recorder's files belongs to which position of PipeWire's clock
/// (`recorder/README.md`, The clock in the state).
#[derive(Clone, Copy, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct FilesClock {
    pub id: u32,
    pub cookie: u32,
    pub position: i64,
    pub nanoseconds: i64,
    pub frame: i64,
}

/// How many frames a second of the files and of the song have, and the round trip of the
/// Recorder.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Rates {
    pub files: i64,
    pub song: i64,
    pub late: Span,
}

impl Anchor {
    fn is_on(&self, files: &FilesClock) -> bool {
        self.id == files.id && self.cookie == files.cookie
    }

    /// The place in the song of a frame of the files, and nothing when the two clocks can't
    /// be compared.
    pub fn place_of(&self, frame: i64, files: &FilesClock, rates: Rates) -> Option<i64> {
        if !self.is_on(files) || rates.files <= 0 {
            return None;
        }
        let since = frame - files.frame - (self.position - files.position);
        let after = real(since) - rates.late.as_seconds() * real(rates.files);
        Some(self.at + even(after * real(rates.song) / real(rates.files)))
    }

    /// The other direction: the frame of the files that has the sound of a place in the song.
    pub fn frame_of(&self, place: i64, files: &FilesClock, rates: Rates) -> Option<i64> {
        if !self.is_on(files) || rates.song <= 0 {
            return None;
        }
        let after = (real(place - self.at) / real(rates.song) + rates.late.as_seconds())
            * real(rates.files);
        Some(files.frame + self.position - files.position + even(after))
    }
}

/// Returns what the player loads for a song. `growing` is the session that is being recorded,
/// with the length of its files. `mounted` is the claim of the archive that the player's pod
/// mounts, and `sides` says how loud a track of a take is on each side.
pub fn load_of(
    song: &Song,
    growing: Option<(&str, i64)>,
    mounted: &str,
    sides: impl Fn(&Take, &str) -> (f64, f64),
) -> Load {
    let mut load = Load {
        song: song.metadata.uid.clone(),
        generation: song.metadata.generation,
        sample_rate: song.spec.sample_rate,
        ..Load::default()
    };
    for layer in &song.spec.layers {
        let mut held = LoadedLayer {
            id: layer.id.clone(),
            pieces: Vec::new(),
        };
        for piece in pieces(song, layer) {
            if piece.open || piece.frames <= 0 {
                continue;
            }
            let uid = &piece.take.recording.uid;
            let track = |name: &String| {
                let (left, right) = sides(piece.take, name);
                LoadedTrack {
                    name: name.clone(),
                    left,
                    right,
                }
            };
            held.pieces.push(LoadedPiece {
                recording: uid.clone(),
                tracks: piece.take.inputs.iter().map(track).collect(),
                from: piece.from,
                frames: piece.frames,
                at: piece.at,
            });
            if !load.recordings.iter().any(|known| known.uid == *uid) {
                let frames = growing
                    .filter(|(growing, _)| growing == uid)
                    .map_or(0, |(_, frames)| frames);
                load.recordings.push(loaded(song, uid, frames, mounted));
            }
        }
        load.layers.push(held);
    }
    load
}

fn loaded(song: &Song, uid: &str, frames: i64, mounted: &str) -> LoadedRecording {
    let mut held = LoadedRecording {
        uid: uid.to_owned(),
        sample_rate: song.spec.sample_rate,
        frames,
        directory: String::new(),
    };
    let Some(known) = recording_in(song, uid) else {
        return held;
    };
    if known.sample_rate > 0 {
        held.sample_rate = known.sample_rate;
    }
    held.frames = held.frames.max(known.frames);
    if let Some(archive) = known
        .archive
        .as_ref()
        .filter(|archive| archive.claim_name == mounted)
    {
        held.directory.clone_from(&archive.directory);
    }
    held
}

#[cfg(test)]
mod tests;
