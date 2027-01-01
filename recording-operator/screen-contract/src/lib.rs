//! One line of `GET /screen`, the full picture of a studio.
//!
//! `control` and this program are in one pod but can be of different
//! versions during an update. So a field that this program doesn't know is
//! ignored, a missing field means that there is nothing to say, and a state
//! that it doesn't know is [`State::Unknown`]. No line that is hard to read
//! can look like Ready.

//!
//! `control` leaves out what there is nothing to say about, as `skip_serializing_if` at the
//! fields says.

mod live;
mod page;
mod play_along;
mod session;

pub use live::{Channel, Chord, Instrument, Part, Pitch, Sequencer, Track, Tuner};
pub use page::{
    Bars, Chart, ChordPlace, Clock, Count, Header, Hint, Loop, Pads, Page, PageName, Place, Row,
    RowKind, SongChord, Square, TypedBar,
};
pub use play_along::{Heard, PlayAlong, PlayAlongPart, PlayAlongState};
pub use session::{Last, LastState, Session};

use serde::{Deserialize, Deserializer, Serialize};
use serde_json::error::Category;

/// What the studio is doing.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum State {
    Ready,
    Starting,
    Recording,
    Interrupted,
    Stopping,
    #[default]
    Unknown,
}

impl<'de> Deserialize<'de> for State {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        Ok(match String::deserialize(from)?.as_str() {
            "ready" => Self::Ready,
            "starting" => Self::Starting,
            "recording" => Self::Recording,
            "interrupted" => Self::Interrupted,
            "stopping" => Self::Stopping,
            _ => Self::Unknown,
        })
    }
}

/// One line of the stream.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Line {
    pub state: State,
    /// Milliseconds on the monotonic clock that also dates the notes.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub now: Option<f64>,
    #[serde(skip_serializing_if = "is_false")]
    pub live: bool,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub instruments: Vec<Instrument>,
    /// The `Sequencer`s that somebody listens to. Nobody knows what another one plays. An
    /// older `control` sends none.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub sequencers: Vec<Sequencer>,
    pub studio: String,
    /// Why the state is what it is, or a warning. It can come with any
    /// state.
    #[serde(skip_serializing_if = "has_no_text")]
    pub message: Option<String>,
    /// The session saves only silence.
    #[serde(skip_serializing_if = "is_false")]
    pub muted: bool,
    /// Nobody can press the space bar.
    #[serde(skip_serializing_if = "is_false")]
    pub no_keyboard: bool,
    /// A pad of the MIDI keyboard doesn't do what its key does.
    #[serde(skip_serializing_if = "is_false")]
    pub no_pads: bool,
    /// Asks for a black screen. An older `control` never sends it, and the
    /// screen then stays lit.
    #[serde(skip_serializing_if = "is_false")]
    pub dark: bool,
    /// The active session.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub session: Option<Session>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tracks: Vec<Track>,
    /// The newest session that is over.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub last: Option<Last>,
    /// An older session that isn't in the archive because of a fault. An
    /// older `control` never sends it.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub unsaved: Option<Last>,
    /// Only a `Recorder` with a tuner has it.
    #[serde(deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tuner: Option<Tuner>,
    /// Only a `Recorder` that splits a song into its parts has it.
    #[serde(rename = "playAlong", deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub play_along: Option<PlayAlong>,
    /// The page that is open. An older `control` never sends it, and the screen
    /// then shows the live view without its keys.
    #[serde(deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub page: Option<Page>,
}

/// What of a line the program can understand. Nobody's audio depends on the
/// tuner or on a song's parts, so what is unreadable about them is absent and
/// the line still counts.
pub(crate) fn known<'de, T: serde::de::DeserializeOwned, D: Deserializer<'de>>(
    from: D,
) -> Result<Option<T>, D::Error> {
    let value = serde_json::Value::deserialize(from)?;
    Ok(serde_json::from_value(value).ok())
}

// An explicit null is digital silence. Only a missing field
// means nobody measured the input.
pub(crate) fn peak<'de, D: Deserializer<'de>>(from: D) -> Result<Option<f64>, D::Error> {
    Ok(Some(
        Option::<f64>::deserialize(from)?.unwrap_or(f64::NEG_INFINITY),
    ))
}

/// The rules for what a line leaves out.
fn is_false(value: &bool) -> bool {
    !value
}

fn is_zero(value: &u64) -> bool {
    *value == 0
}

fn has_no_text(value: &Option<String>) -> bool {
    value.as_deref().is_none_or(str::is_empty)
}

fn has_no_number<T: Default + PartialEq>(value: &Option<T>) -> bool {
    value.as_ref().is_none_or(|value| *value == T::default())
}

/// Reads one line. A line that isn't a JSON object of this shape, or that
/// contradicts itself, is an error, and the caller shows Unknown. The error is for
/// the log, so it quotes nothing: the line can have what somebody types.
pub fn read(text: &str) -> Result<Line, String> {
    // serde also reads an array as a struct, by the order of the fields.
    if !text.trim_start().starts_with('{') {
        return Err("the line isn't a JSON object".into());
    }
    let line: Line = serde_json::from_str(text).map_err(|error| {
        let what = match error.classify() {
            Category::Data => "a field has a wrong value",
            _ => "it isn't JSON",
        };
        format!("{what}, at column {} of {}", error.column(), text.len())
    })?;
    match (line.state, &line.session) {
        (State::Ready, Some(_)) => Err("a ready line has a session".into()),
        (State::Recording, None) => Err("a recording line has no session".into()),
        _ => Ok(line),
    }
}

#[cfg(test)]
mod tests;
