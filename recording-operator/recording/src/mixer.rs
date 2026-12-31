//! The Mixer of studio-operator, and the commands that a screen writes to its status.

use std::collections::BTreeMap;

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::json::is_zero;
use crate::{Condition, Metadata, Object, SelectedSource, SourceSelector, Unknown};

/// A mixer that the operator reads over the network, and whose audio reaches a machine
/// as a `Source`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Mixer {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: MixerSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: MixerStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Mixer {
    const GROUP: &'static str = "studio.liken.sh";
    const KIND: &'static str = "Mixer";
    const PLURAL: &'static str = "mixers";
    const NAMESPACED: bool = false;

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

/// It has one block that says how to reach the mixer.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MixerSpec {
    pub source: SourceSelector,
    #[serde(skip_serializing_if = "is_zero")]
    pub behringer: Option<Behringer>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Reaches a mixer of Behringer's X Air series.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Behringer {
    /// A host name or an IP address, with an optional UDP port.
    pub address: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the operator read from a mixer, and the `Source` that the spec selected.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MixerStatus {
    /// The address that the readings came from. They stay while the mixer is off.
    #[serde(skip_serializing_if = "is_zero")]
    pub address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub model: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub firmware: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub inputs: Vec<MixerInput>,
    #[serde(skip_serializing_if = "is_zero")]
    pub source: SelectedSourceObject,
    #[serde(skip_serializing_if = "is_zero")]
    pub behringer: Option<BehringerStatus>,
    /// What a screen or a person asked for. The operator never writes it, and `results`
    /// is what became of it.
    #[serde(skip_serializing_if = "is_zero")]
    pub commands: Option<MixerCommands>,
    #[serde(skip_serializing_if = "is_zero")]
    pub results: Option<MixerResults>,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A [`SelectedSource`] that is an object of its own.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SelectedSourceObject {
    #[serde(flatten)]
    pub selected: SelectedSource,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The only changes that the operator makes at a mixer. `mute` is by input, so two quick
/// presses on two inputs don't replace each other. A key is the number of an input, or
/// `aux`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MixerCommands {
    #[serde(skip_serializing_if = "is_zero")]
    pub mute: BTreeMap<String, MuteCommand>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Mutes one input, or ends its mute.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MuteCommand {
    /// A value that no other command has.
    pub id: String,
    pub at: Timestamp,
    /// The state that somebody wants, and not a change of it.
    pub muted: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// It has the same keys as [`MixerCommands`].
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MixerResults {
    #[serde(skip_serializing_if = "is_zero")]
    pub mute: BTreeMap<String, CommandResult>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What became of the command with the same id.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct CommandResult {
    pub id: String,
    /// `Confirmed` or `Failed`.
    pub result: String,
    /// It's empty after `Confirmed`.
    #[serde(skip_serializing_if = "is_zero")]
    pub reason: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// An input of the mixer.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MixerInput {
    pub number: i64,
    /// It's empty when nobody has named the input on the mixer.
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    /// It's absent when the mixer hasn't reported it.
    #[serde(skip_serializing_if = "is_zero")]
    pub muted: Option<bool>,
    /// A decimal number, or -inf. It's empty unless the audio interface takes the input
    /// after its fader.
    #[serde(skip_serializing_if = "is_zero")]
    pub fader_decibels: String,
    /// It's absent for an input that takes its signal from somewhere else.
    #[serde(skip_serializing_if = "is_zero")]
    pub preamp: Option<Preamp>,
    /// The USB channel that the input takes its sound from, and 0 while it listens to its
    /// jack.
    #[serde(rename = "fromUSB", skip_serializing_if = "is_zero")]
    pub from_usb: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The microphone preamp that an input takes its signal from.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Preamp {
    pub number: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub gain_decibels: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub phantom_power: Option<bool>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What only a Behringer mixer reports.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct BehringerStatus {
    /// The routing of the mixer's USB interface, by channel.
    #[serde(skip_serializing_if = "is_zero")]
    pub usb: Vec<UsbChannel>,
    /// The stereo aux input, whose two sides have the signals `AuxL` and `AuxR`.
    #[serde(skip_serializing_if = "is_zero")]
    pub aux: Option<AuxInput>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The aux input of a Behringer mixer.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AuxInput {
    #[serde(skip_serializing_if = "is_zero")]
    pub name: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub muted: Option<bool>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One channel that the mixer sends over USB.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct UsbChannel {
    pub channel: i64,
    /// The source of the channel, and the number of the input when it is one.
    #[serde(skip_serializing_if = "is_zero")]
    pub signal: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub input: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub tap: String,
    #[serde(flatten)]
    pub other: Unknown,
}
