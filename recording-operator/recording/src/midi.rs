//! The kinds of midi-operator, with only the fields that the screen's programs read. The
//! rest is in `other`.

use serde::{Deserialize, Serialize};

use crate::json::is_zero;
use crate::{Condition, Metadata, Object, Unknown};

/// A MIDI clock that programs follow.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MidiClock {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: MidiClockSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: MidiClockStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for MidiClock {
    const GROUP: &'static str = "midi.liken.sh";
    const KIND: &'static str = "MidiClock";
    const PLURAL: &'static str = "midiclocks";
    const NAMESPACED: bool = false;

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

impl MidiClock {
    /// Says whether midi-operator sends the clock itself.
    pub fn sent_by_itself(&self) -> bool {
        self.spec.internal.as_ref().is_some_and(|sent| sent.running)
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MidiClockSpec {
    #[serde(skip_serializing_if = "is_zero")]
    pub internal: Option<SentByItself>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The clock that midi-operator sends itself.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SentByItself {
    #[serde(skip_serializing_if = "is_zero")]
    pub running: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MidiClockStatus {
    #[serde(skip_serializing_if = "is_zero")]
    pub node: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub running: bool,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A program that plays an instrument on a [`MidiClock`].
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Sequencer {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: SequencerSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: SequencerStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Sequencer {
    const GROUP: &'static str = "midi.liken.sh";
    const KIND: &'static str = "Sequencer";
    const PLURAL: &'static str = "sequencers";

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SequencerSpec {
    pub clock: String,
    pub plays: Plays,
    /// The other ports that the program reads.
    #[serde(skip_serializing_if = "is_zero")]
    pub hears: Vec<Unknown>,
    /// It's there for a program that plays somebody's files.
    #[serde(skip_serializing_if = "is_zero")]
    pub files: Option<Unknown>,
    /// It's empty when the program plays its own default.
    #[serde(skip_serializing_if = "is_zero")]
    pub pattern: String,
    /// It's empty when the program plays the form that goes with its pattern.
    #[serde(skip_serializing_if = "is_zero")]
    pub form: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub muted: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The instrument of a Sequencer: the name of a Synthesizer or a selector. A program that
/// only listens has neither.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Plays {
    #[serde(skip_serializing_if = "is_zero")]
    pub synthesizer: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub selector: String,
    pub channel: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SequencerStatus {
    #[serde(skip_serializing_if = "is_zero")]
    pub node: String,
    /// The `MidiPort` with what it plays. It's there while the pod of the Sequencer
    /// restarts, and when it's muted.
    #[serde(skip_serializing_if = "is_zero")]
    pub port: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub patterns: Vec<Pattern>,
    #[serde(skip_serializing_if = "is_zero")]
    pub forms: Vec<Form>,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Something that a Sequencer can play. One without a meter plays in every meter.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Pattern {
    pub name: String,
    /// The number that selects it. Without a choice, the program plays the lowest one.
    #[serde(skip_serializing_if = "is_zero")]
    pub program: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub style: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub beats: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub unit: i64,
    /// The name of the form that goes with it, when that isn't the one of its style.
    #[serde(skip_serializing_if = "is_zero")]
    pub form: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What a Sequencer does with its pattern in larger circles, such as a fill every 8 bars. One
/// without a meter goes with every pattern.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Form {
    pub name: String,
    pub number: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub beats: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub unit: i64,
    /// The styles of the patterns that it goes with.
    #[serde(skip_serializing_if = "is_zero")]
    pub default_for: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// An instrument that midi-operator can ask what it plays.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Synthesizer {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: SynthesizerStatus,
    /// It has the spec too.
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Synthesizer {
    const GROUP: &'static str = "midi.liken.sh";
    const KIND: &'static str = "Synthesizer";
    const PLURAL: &'static str = "synthesizers";
    const NAMESPACED: bool = false;

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SynthesizerStatus {
    /// The Performance or, when the instrument plays one patch, that patch.
    #[serde(skip_serializing_if = "is_zero")]
    pub selection: Option<Sound>,
    /// It's empty when the instrument plays one patch.
    #[serde(skip_serializing_if = "is_zero")]
    pub parts: Vec<SynthesizerPart>,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A place in the memory of a synthesizer and what is there.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Sound {
    pub group: String,
    pub number: i64,
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub channel: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What one MIDI channel of a synthesizer plays.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SynthesizerPart {
    pub number: i64,
    pub channel: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub patch: Option<Sound>,
    #[serde(skip_serializing_if = "is_zero")]
    pub rhythm_set: Option<Sound>,
    #[serde(skip_serializing_if = "is_zero")]
    pub level: Option<i64>,
    #[serde(skip_serializing_if = "is_zero")]
    pub pan: Option<i64>,
    #[serde(flatten)]
    pub other: Unknown,
}
