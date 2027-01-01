use serde::{Deserialize, Serialize};

use crate::json::is_zero;
use crate::{
    Channels, Clock, ClockStatus, Condition, LastStart, Metadata, Object, Unknown, Volume,
};

/// The settings that every session of a studio repeats, and the screen that starts one.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Recorder {
    #[serde(skip_serializing_if = "is_zero")]
    pub api_version: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub kind: String,
    pub metadata: Metadata,
    pub spec: RecorderSpec,
    #[serde(skip_serializing_if = "is_zero")]
    pub status: RecorderStatus,
    #[serde(flatten)]
    pub other: Unknown,
}

impl Object for Recorder {
    const GROUP: &'static str = "recording.liken.sh";
    const KIND: &'static str = "Recorder";
    const PLURAL: &'static str = "recorders";

    fn metadata(&self) -> &Metadata {
        &self.metadata
    }
}

/// What a person asks for. An edit applies to the next session, because a Recording has
/// a copy of what it needs.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecorderSpec {
    pub studio: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub channels: Channels,
    pub outbox: Volume,
    pub archive: Volume,
    #[serde(skip_serializing_if = "is_zero")]
    pub time_zone: String,
    /// A duration as Go writes it. The API server fills in the default, 12h.
    #[serde(skip_serializing_if = "is_zero")]
    pub max_duration: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub screen: Option<Screen>,
    #[serde(skip_serializing_if = "is_zero")]
    pub live: Option<Live>,
    #[serde(skip_serializing_if = "is_zero")]
    pub tuner: Option<Tuner>,
    #[serde(skip_serializing_if = "is_zero")]
    pub play_along: Option<PlayAlong>,
    #[serde(skip_serializing_if = "is_zero")]
    pub chords: Option<Chords>,
    #[serde(skip_serializing_if = "is_zero")]
    pub layers: Option<Layers>,
    #[serde(skip_serializing_if = "is_zero")]
    pub pads: Option<Pads>,
    #[serde(skip_serializing_if = "is_zero")]
    pub clock: Option<Clock>,
    #[serde(flatten)]
    pub other: Unknown,
}

impl RecorderSpec {
    /// The settings of the clock, and nothing when there is none. It needs no screen,
    /// because kubectl can start a clock too.
    pub fn sends_clock(&self) -> Option<&Clock> {
        self.clock
            .as_ref()
            .filter(|clock| !clock.name.is_empty() && !clock.playback.is_empty())
    }
}

/// The pod that shows the state of the studio and reads a keyboard.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Screen {
    /// A ResourceClaimTemplate in the Recorder's namespace, with the requests display,
    /// render, and keyboard.
    pub resource_claim_template_name: String,
    /// How long the screen shows nothing but Ready before it goes black, as a duration
    /// that Go reads.
    #[serde(skip_serializing_if = "is_zero")]
    pub dark_after: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the screen shows of the music between sessions. It shows notes during one too.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Live {
    /// The levels come from the mixer, which measures its own inputs.
    #[serde(skip_serializing_if = "is_zero")]
    pub levels: bool,
    /// The notes come from the listener, a pod that claims MIDI ports.
    #[serde(skip_serializing_if = "is_zero")]
    pub notes: bool,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Lets the screen show the pitch of the channels that somebody plays.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Tuner {
    /// Names of the Studio. Without any, the tuner hears every channel that the Recorder
    /// records.
    #[serde(skip_serializing_if = "is_zero")]
    pub inputs: Vec<String>,
    /// An entry of the Studio's `playback`, through whose machine the tuner reaches the audio
    /// interface. Without a name, it's the first one.
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: String,
    /// The pitch of A4. The API server fills in the default, 440.
    #[serde(skip_serializing_if = "is_zero")]
    pub reference_hertz: i64,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Takes parts out of a song that plays, so that somebody in the room can play them. No
/// field is required, because the keys write `without` with a field manager of their
/// own.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlayAlong {
    /// The name of a backing track of the Studio.
    #[serde(skip_serializing_if = "is_zero")]
    pub backing_track: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub model: PlayAlongModel,
    /// The names of the parts that nobody hears.
    #[serde(skip_serializing_if = "is_zero")]
    pub without: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What splits a song into its parts.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlayAlongModel {
    #[serde(skip_serializing_if = "is_zero")]
    pub image: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// The chord finder, which finds the chords of some inputs.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Chords {
    /// Names of the Studio. Without any, there is no chord finder. When several sound,
    /// the first one in the list is on the line of the live view.
    #[serde(skip_serializing_if = "is_zero")]
    pub inputs: Vec<String>,
    /// The entry of the Studio's playback whose Sink the chord finder claims. Without it, that is
    /// the first one.
    #[serde(skip_serializing_if = "is_zero")]
    pub playback: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub model: ChordsModel,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A net in place of the chord finder's own.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ChordsModel {
    #[serde(skip_serializing_if = "is_zero")]
    pub image: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Lets somebody record a Song in layers.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Layers {
    /// An entry of the Studio's `playback`, on which the layers and the click play.
    pub playback: String,
    /// How much later than PipeWire says a sound comes back through the converters of
    /// the mixer, as a duration that Go reads, such as 6.08ms.
    #[serde(skip_serializing_if = "is_zero")]
    pub round_trip: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Lets the pads of a MIDI keyboard do what keys of the page do.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Pads {
    /// A name in the Studio's `playedFrom`.
    pub port: String,
    /// The MIDI channel on which the pads send, from 1.
    pub channel: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub keys: Vec<PadKey>,
    /// How the pads lie, by the numbers of their notes: the rows from the top, and each one
    /// from the left.
    #[serde(skip_serializing_if = "is_zero")]
    pub rows: Vec<Vec<i64>>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// One pad, by the number of its MIDI note, and the name of its key.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PadKey {
    pub note: i64,
    pub key: String,
    /// What is printed on the pad. It can be empty.
    #[serde(skip_serializing_if = "is_zero")]
    pub label: String,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the operator knows about the screen and the programs that serve it. An address is
/// an ip:port, and empty while that program doesn't run.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct RecorderStatus {
    #[serde(skip_serializing_if = "is_zero")]
    pub listener_address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub sequencer_listener: Option<SequencerListener>,
    #[serde(skip_serializing_if = "is_zero")]
    pub tuner_address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub chords_address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub splitter_address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub player_address: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub conductor_address: String,
    /// It's absent until the splitter has read the model of the spec.
    #[serde(skip_serializing_if = "is_zero")]
    pub play_along: Option<PlayAlongStatus>,
    /// It's absent while no conductor runs.
    #[serde(skip_serializing_if = "is_zero")]
    pub clock: Option<ClockStatus>,
    /// The last start that `clock` had. It stays when the conductor's pod is gone, so
    /// that the next pod doesn't act on the same `startAt` again.
    #[serde(skip_serializing_if = "is_zero")]
    pub last_start: Option<LastStart>,
    #[serde(skip_serializing_if = "is_zero")]
    pub conditions: Vec<Condition>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// Where the notes of the Sequencers are, and whose.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SequencerListener {
    pub address: String,
    pub sequencers: Vec<String>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// What the splitter said about its model. It stays while the splitter restarts.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlayAlongStatus {
    /// The image of the model that the rest is about.
    pub image: String,
    pub model: String,
    pub node: String,
    /// The splitter's claim for the Sink.
    pub resource_claim_name: String,
    /// In the order of the model.
    pub parts: Vec<PlayAlongPart>,
    #[serde(flatten)]
    pub other: Unknown,
}

/// A part of a song, such as vocals.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PlayAlongPart {
    pub name: String,
    /// The letter that takes it out and brings it back, from a to z. It's empty for a
    /// part without one.
    #[serde(skip_serializing_if = "is_zero")]
    pub key: String,
    #[serde(flatten)]
    pub other: Unknown,
}
