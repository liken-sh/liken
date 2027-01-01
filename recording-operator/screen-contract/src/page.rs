//! The page that is open, with its rows and its keys.

use serde::{Deserialize, Serialize};

use crate::{has_no_number, has_no_text, is_false, known};

/// The page that is open, with its rows and its keys.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Page {
    pub name: PageName,
    /// Absent on the live view.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub header: Option<Header>,
    /// Somebody plays a take now, after its count-in.
    #[serde(default)]
    #[serde(skip_serializing_if = "is_false")]
    pub taking: bool,
    #[serde(default)]
    pub rows: Vec<Row>,
    /// Only on the page of a song.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub chart: Option<Chart>,
    /// The number of a count-in or a lead-in.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub count: Option<Count>,
    /// Where the clock of the room is, while it runs. Only on the live view.
    #[serde(default, deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub clock: Option<Clock>,
    /// The tempo and the meter while the clock stands.
    #[serde(skip_serializing_if = "has_no_text")]
    pub tempo: Option<String>,
    /// The chord loop of that clock. Only on the live view.
    #[serde(default, deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub r#loop: Option<Loop>,
    /// Which pads do what the space bar does.
    #[serde(skip_serializing_if = "has_no_text")]
    pub pad: Option<String>,
    /// The pads as they lie. An older `control` doesn't send them, and none come while no pad
    /// works. `pad` and the pads in `foot` and `help` are there all the same, for an older
    /// screen and for pads that this one has no room to draw.
    #[serde(default, deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub pads: Option<Pads>,
    #[serde(default)]
    pub foot: Vec<Hint>,
    /// The list of all keys. While it is there, it has the place of the rows.
    #[serde(skip_serializing_if = "has_no_hints")]
    pub help: Option<Vec<Hint>>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum PageName {
    Main,
    Songs,
    Song,
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Header {
    pub state: String,
    #[serde(skip_serializing_if = "has_no_text")]
    pub fact: Option<String>,
    #[serde(skip_serializing_if = "is_false")]
    pub quiet: bool,
    /// What the space bar does.
    #[serde(skip_serializing_if = "has_no_text")]
    pub action: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Row {
    pub kind: RowKind,
    #[serde(skip_serializing_if = "has_no_text")]
    pub cap: Option<String>,
    pub name: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub print: Vec<String>,
    /// What a `Sequencer` does with its pattern in larger circles.
    #[serde(skip_serializing_if = "has_no_text")]
    pub form: Option<String>,
    /// Keys in the small print that change this row.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub caps: Vec<String>,
    #[serde(skip_serializing_if = "has_no_text")]
    pub note: Option<String>,
    /// The tracks of the line whose sound the row shows.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tracks: Vec<String>,
    /// The tracks with the sound of what a `Sequencer` plays. Without them, nobody knows
    /// where to hear it.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub plays_into: Vec<String>,
    /// The MIDI channel on which a `Sequencer` plays, from 1 to 16.
    #[serde(skip_serializing_if = "has_no_number")]
    pub channel: Option<u8>,
    /// What `GET /waves` calls the wave of the row.
    #[serde(skip_serializing_if = "has_no_text")]
    pub wave: Option<String>,
    /// Where the take that is being played begins, in seconds of the song.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub take_from: Option<f64>,
    #[serde(skip_serializing_if = "is_false")]
    pub lit: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub muted: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub soloed: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub dim: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub thrown_away: bool,
    /// Somebody just deleted this layer.
    #[serde(skip_serializing_if = "is_false")]
    pub deleted: bool,
    /// Somebody types the name, and `name` has the text so far.
    #[serde(skip_serializing_if = "is_false")]
    pub typing: bool,
}

fn has_no_hints(value: &Option<Vec<Hint>>) -> bool {
    value.as_deref().is_none_or(<[Hint]>::is_empty)
}

impl Row {
    /// What the page says about a layer or a take that is gone.
    pub fn gone(&self) -> Option<&'static str> {
        match () {
            () if self.deleted => Some("deleted"),
            () if self.thrown_away => Some("thrown away"),
            () => None,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum RowKind {
    Input,
    Song,
    Session,
    Click,
    Layer,
    New,
    /// A program that plays an instrument on the clock of the room.
    Sequencer,
    /// A kind that this program doesn't know.
    #[default]
    #[serde(other)]
    Other,
}

/// The whole song, with its times in seconds from its start.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Chart {
    pub from: f64,
    pub to: f64,
    /// What is heard at the time of the line. It moves on while the song runs.
    pub position: f64,
    #[serde(default)]
    #[serde(skip_serializing_if = "is_false")]
    pub runs: bool,
    /// Where the next take begins.
    pub place: f64,
    #[serde(default)]
    pub places: Vec<Place>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub bars: Option<Bars>,
    /// The chords of the song, in their order. Absent while nobody looks for any.
    #[serde(default)]
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub chords: Vec<SongChord>,
    /// The frames of a second, for `GET /waves`.
    pub sample_rate: u32,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Place {
    pub at: f64,
    pub label: String,
}

/// A chord of the song, and the seconds at which it begins and ends.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct SongChord {
    pub at: f64,
    pub to: f64,
    /// Empty where something sounds whose chord nobody is sure of. The page then shows nothing.
    #[serde(default)]
    #[serde(skip_serializing_if = "String::is_empty")]
    pub name: String,
}

/// A bar line, and the time from one to the next.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct Bars {
    pub at: f64,
    pub seconds: f64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Count {
    pub number: u32,
    pub words: String,
    #[serde(default)]
    #[serde(skip_serializing_if = "is_false")]
    pub dim: bool,
}

/// Where the clock of the room is.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Clock {
    /// The tempo and the meter.
    pub tempo: String,
    /// The bar, or what the clock does.
    pub place: String,
    /// Absent while nobody knows it.
    #[serde(skip_serializing_if = "has_no_number")]
    pub beat: Option<u32>,
    /// The beats are counted for somebody who begins.
    #[serde(default)]
    #[serde(skip_serializing_if = "is_false")]
    pub count_in: bool,
}

/// The chord loop of the clock, or the chords of a song in its place.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Loop {
    /// The chords of each bar, at most two. A bar without one isn't known yet.
    pub bars: Vec<Vec<String>>,
    /// The chord that plays, and the one that follows it.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub now: Option<ChordPlace>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub next: Option<ChordPlace>,
    /// When the bar of `now` begins and ends, in the milliseconds of the line.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub from: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub until: Option<f64>,
    /// These are the last chords of a song and the next one. A bar without one has nothing
    /// in it.
    #[serde(skip_serializing_if = "is_false")]
    pub heard: bool,
    /// Whose chords these are, when somebody could take them for the loop.
    #[serde(skip_serializing_if = "has_no_text")]
    pub name: Option<String>,
    /// Nobody plays the loop.
    #[serde(skip_serializing_if = "is_false")]
    pub off: bool,
    /// Somebody teaches it now.
    #[serde(skip_serializing_if = "is_false")]
    pub taught: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub typing: Option<TypedBar>,
}

impl Loop {
    /// How much of the lit bar is over at this second, up to all of it.
    pub fn over(&self, now: f64) -> Option<f32> {
        let (from, until) = (self.from?, self.until?);
        let over = (now * 1000. - from) / (until - from);
        (until > from).then_some(over.clamp(0., 1.) as f32)
    }
}

/// A bar of the loop, and one of its chords. Both count from 1.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct ChordPlace {
    pub bar: usize,
    pub chord: usize,
}

/// The bar that somebody changes, with what they typed. It can be the one after the last bar.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct TypedBar {
    pub bar: usize,
    pub text: String,
}

/// The pads of a keyboard, and the keys that none of them has.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Pads {
    /// The rows from the top, each one from the left.
    pub rows: Vec<Vec<Square>>,
    /// The hints of the foot for the keys without a pad in `rows`.
    pub others: Vec<Hint>,
}

/// One pad, and what a hit of it does now.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Square {
    /// Absent for a pad that does nothing now.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub does: String,
    /// The key that does the same. Absent while that key types a letter.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub key: String,
    /// What is printed on the pad.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub label: String,
    /// A hit ends a recording.
    #[serde(skip_serializing_if = "is_false")]
    pub ends: bool,
}

/// Some keys and what they do.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Hint {
    pub keys: String,
    pub does: String,
    /// Which pads do the same.
    #[serde(default)]
    #[serde(skip_serializing_if = "has_no_text")]
    pub pad: Option<String>,
}
