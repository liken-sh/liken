//! The song that somebody plays along to.

use serde::{Deserialize, Deserializer, Serialize};

use crate::{has_no_text, is_false, peak};

/// A song from a backing track that plays without the parts that somebody
/// turned off.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct PlayAlong {
    /// The tracks of the song as it comes in.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tracks: Vec<String>,
    pub state: PlayAlongState,
    /// Why the song can't be split, when its state is `failed`.
    #[serde(skip_serializing_if = "has_no_text")]
    pub message: Option<String>,
    /// How much later than its tracks the song is heard, in seconds.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub delay: Option<f64>,
    /// In how many seconds the song is heard, at the time of the line. An older
    /// `control` never sends it, and one that began later than the song doesn't
    /// know it.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub left: Option<f64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub parts: Vec<PlayAlongPart>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub heard: Option<Heard>,
    /// A recorder is saving what is heard.
    #[serde(skip_serializing_if = "is_false")]
    pub saved: bool,
    /// The letters of the parts do nothing now, because the clock of the room runs.
    #[serde(skip_serializing_if = "is_false")]
    pub rests: bool,
}

/// What the player hears since the line before, in dBFS.
#[derive(Debug, Clone, Copy, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Heard {
    #[serde(deserialize_with = "peak")]
    pub left: Option<f64>,
    #[serde(deserialize_with = "peak")]
    pub right: Option<f64>,
}

/// A part of the song, such as its vocals.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct PlayAlongPart {
    pub name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub key: String,
    /// Somebody turned it off.
    pub out: bool,
}

/// What happens to the song.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum PlayAlongState {
    Loading,
    Silent,
    /// It plays, and nobody hears it yet.
    Starting,
    Playing,
    /// The parts aren't ready in time.
    Late,
    /// People hear its tracks themselves, at once and with every part.
    Direct,
    Failed,
    /// A state that this program doesn't know. The screen then says nothing
    /// about it.
    #[default]
    Other,
}

impl<'de> Deserialize<'de> for PlayAlongState {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "loading" => Self::Loading,
            "silent" => Self::Silent,
            "starting" => Self::Starting,
            "playing" => Self::Playing,
            "late" => Self::Late,
            "direct" => Self::Direct,
            "failed" => Self::Failed,
            _ => Self::Other,
        })
    }
}
