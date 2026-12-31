//! The wiring of the Studio at the moment the operator chose a session's interface. The
//! whole session uses it, so an edit of the Studio changes nothing in it.

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::Unknown;
use crate::json::is_zero;

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Snapshot {
    /// It orders the Recordings that want one interface.
    pub taken_at: Timestamp,
    /// The `Source` of audio-operator, and what requests its device.
    pub source: String,
    pub class: String,
    pub selector: String,
    /// It's empty for an interface that isn't a Mixer.
    #[serde(skip_serializing_if = "is_zero")]
    pub mixer: String,
    pub tracks: Vec<Track>,
    pub channels: Vec<NumberedChannel>,
    #[serde(skip_serializing_if = "is_zero")]
    pub groups: Vec<Group>,
    /// Every instrument of the Studio, also the ones whose ports weren't there.
    #[serde(skip_serializing_if = "is_zero")]
    pub instruments: Vec<RecordedInstrument>,
    /// It's absent for a session that doesn't save the song.
    #[serde(skip_serializing_if = "is_zero")]
    pub play_along: Option<BackingSource>,
    /// The inputs of `spec.chords`, in their order.
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: Vec<ChordInput>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A channel that the session records.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Track {
    pub number: i64,
    pub name: String,
    /// Where the mixer takes the signal of the channel, in the mixer's own notation.
    #[serde(skip_serializing_if = "is_zero")]
    pub tap: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One channel of an audio interface, counted from 1, with the name of what is plugged in.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct NumberedChannel {
    pub number: i64,
    pub name: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A set of channels and other groups of the Studio.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Group {
    pub name: String,
    pub members: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// An instrument whose notes a session can save beside its sound.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecordedInstrument {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub synthesizer: String,
    /// The tracks that carry the instrument's sound.
    #[serde(skip_serializing_if = "is_zero")]
    pub returns: Vec<String>,
    #[serde(skip_serializing_if = "is_zero")]
    pub ports: Vec<Port>,
    #[serde(skip_serializing_if = "is_zero")]
    pub parts: Vec<Part>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A `MidiPort` whose messages the recorder saves.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Port {
    pub name: String,
    /// `PlayedFrom` or `Out`, as in the Studio.
    pub role: String,
    /// The port's request in the session's claim for MIDI. It's unique in the session,
    /// and a port's name is unique only in its instrument.
    pub request: String,
    pub class: String,
    pub selector: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The sound that a MIDI channel of an instrument plays.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Part {
    pub number: i64,
    pub channel: i64,
    pub patch: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the splitter offered when the session began.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BackingSource {
    pub model: String,
    /// The PipeWire node that carries the song and its parts.
    pub node: String,
    /// The splitter's claim for the Sink, which the song's pod uses too.
    pub resource_claim_name: String,
    /// In the order of the node's channels, after the two sides of the whole song.
    pub parts: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A name of the Studio whose chords a session saves.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ChordInput {
    pub name: String,
    /// The tracks that carry its sound. It's empty when the session records none.
    #[serde(skip_serializing_if = "is_zero")]
    pub tracks: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}
