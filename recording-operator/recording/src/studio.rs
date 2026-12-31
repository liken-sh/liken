//! The Studio of studio-operator: which channel of which audio interface each instrument
//! or microphone is plugged into.

use serde::{Deserialize, Serialize};

use crate::json::is_zero;
use crate::{Condition, Group, Metadata, NumberedChannel, Object, Unknown};

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Studio {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: StudioSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: StudioStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Studio {
    const GROUP: &'static str = "studio.liken.sh";
    const KIND: &'static str = "Studio";
    const PLURAL: &'static str = "studios";

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct StudioSpec {
    pub sources: Vec<SourceEntry>,
    #[serde(skip_serializing_if = "is_zero")]
    pub groups: Vec<Group>,
    #[serde(skip_serializing_if = "is_zero")]
    pub instruments: Vec<Instrument>,
    /// The channels that a computer plays on. Any number of programs can use one entry.
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: Vec<Playback>,
    #[serde(skip_serializing_if = "is_zero")]
    pub backing_tracks: Vec<BackingTrack>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One audio interface and the channels of it that have something plugged in. It has
/// either a Mixer, or a name and a selector.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SourceEntry {
    #[serde(skip_serializing_if = "is_zero")]
    pub mixer: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub source: Option<SourceSelector>,
    pub channels: Vec<NumberedChannel>,
    #[serde(flatten)]
    pub other: Unknown,
}

impl SourceEntry {
    /// The name that the status uses for the entry: the one of its Mixer, or its own.
    pub fn entry_name(&self) -> &str {
        if self.mixer.is_empty() {
            return &self.name;
        }
        &self.mixer
    }
}

/// Selects one capture device the way a request of a `ResourceClaim` does.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SourceSelector {
    pub class: String,
    pub selector: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Joins the notes of an instrument to its sound. It has either a Synthesizer or a port.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Instrument {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub synthesizer: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub port: Option<PortSelector>,
    #[serde(skip_serializing_if = "is_zero")]
    pub played_from: Vec<PlayedFrom>,
    /// The channels and groups of the Studio that carry the instrument's sound.
    #[serde(skip_serializing_if = "is_zero")]
    pub returns: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Selects one `MidiPort` the way a request of a `ResourceClaim` does.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PortSelector {
    #[serde(skip_serializing_if = "is_zero")]
    pub class: String,
    pub selector: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A port whose notes play the instrument, such as a keyboard's.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlayedFrom {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub class: String,
    pub selector: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The channels of an interface that carry what a computer plays. Nothing is plugged in
/// there, so they are numbers and not names.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Playback {
    pub name: String,
    pub mixer: String,
    /// One or two numbers, with the left one first.
    pub channels: Vec<i64>,
    #[serde(skip_serializing_if = "is_zero")]
    pub class: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A song that people play along to, such as the one from a phone, and the channels of
/// the Studio that it arrives on.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BackingTrack {
    pub name: String,
    /// One or two names of channels, with the left one first.
    pub channels: Vec<String>,
    /// An entry of `playback`, on which a program can send the song back.
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What studio-operator found. Each list has one entry for each entry of the same list
/// in the spec, in the same order.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct StudioStatus {
    #[serde(skip_serializing_if = "is_zero")]
    pub sources: Vec<SourceStatus>,
    /// It's empty while the wiring has a fault.
    #[serde(skip_serializing_if = "is_zero")]
    pub groups: Vec<GroupChannels>,
    #[serde(skip_serializing_if = "is_zero")]
    pub instruments: Vec<InstrumentStatus>,
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: Vec<PlaybackStatus>,
    #[serde(skip_serializing_if = "is_zero")]
    pub backing_tracks: Vec<BackingTrackStatus>,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The interface behind one entry of `sources`, and what its mixer reports about each
/// named channel.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SourceStatus {
    /// The name of the entry, as [`SourceEntry::entry_name`] has it.
    pub name: String,
    #[serde(flatten)]
    pub selected: SelectedSource,
    #[serde(skip_serializing_if = "is_zero")]
    pub channels: Vec<ChannelStatus>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The result of a [`SourceSelector`]. Its unknown fields are in the type that has it.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SelectedSource {
    /// What the operator evaluated, so a `ResourceClaim` made from it requests the same
    /// device.
    #[serde(skip_serializing_if = "is_zero")]
    pub class: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub selector: String,
    /// The `Source` that matched, and the machine that has it. Both are empty until
    /// there is exactly one.
    #[serde(skip_serializing_if = "is_zero")]
    pub source: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub node: String,
}

/// One named channel beside what its mixer reports for it.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ChannelStatus {
    pub number: i64,
    pub name: String,
    #[serde(flatten)]
    pub capture: Capture,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What a mixer sends on one channel of its audio interface.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Capture {
    /// The mixer's label of the signal, such as Ch01 or Bus1.
    #[serde(skip_serializing_if = "is_zero")]
    pub signal: String,
    /// The name that the mixer has for the input, when the signal is an input.
    #[serde(skip_serializing_if = "is_zero")]
    pub mixer_name: String,
    /// Where the mixer takes the signal, in the mixer's own notation.
    #[serde(skip_serializing_if = "is_zero")]
    pub tap: String,
}

/// A group with the names of its channels, in the order of the wiring and each once.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct GroupChannels {
    pub name: String,
    pub channels: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the operator found for an instrument.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct InstrumentStatus {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub synthesizer: String,
    /// The ports of `playedFrom`, in the order of the spec, and then the instrument's
    /// own.
    #[serde(skip_serializing_if = "is_zero")]
    pub ports: Vec<InstrumentPort>,
    #[serde(skip_serializing_if = "is_zero")]
    pub returns: Vec<InstrumentReturn>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One `MidiPort` of an instrument.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct InstrumentPort {
    /// The name from `playedFrom`, or in or out.
    pub name: String,
    /// `PlayedFrom`, `In`, or `Out`.
    pub role: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub class: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub selector: String,
    /// It's empty until the port is found, as `node` is.
    #[serde(skip_serializing_if = "is_zero")]
    pub midi_port: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub node: String,
    /// Whether a `MidiConnection` carries the notes of a `PlayedFrom` port to the
    /// instrument.
    #[serde(skip_serializing_if = "is_zero")]
    pub connected: Option<bool>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One channel that carries an instrument's sound.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct InstrumentReturn {
    pub channel: String,
    /// The name of the channel's entry of `sources`.
    pub source: String,
    pub number: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The `Sink` behind one entry of `playback`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlaybackStatus {
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub sink: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub node: String,
    pub class: String,
    /// It's empty while no claim can have the Sink.
    #[serde(skip_serializing_if = "is_zero")]
    pub selector: String,
    pub channels: Vec<i64>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the operator found for a backing track.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BackingTrackStatus {
    pub name: String,
    /// It's empty when a name in the spec isn't a channel.
    #[serde(skip_serializing_if = "is_zero")]
    pub channels: Vec<BackingChannel>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One channel of a backing track.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BackingChannel {
    pub channel: String,
    pub number: i64,
    pub source: String,
    #[serde(flatten)]
    pub other: Unknown,
}
