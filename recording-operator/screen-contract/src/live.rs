//! What somebody plays: the levels, the pitches, and the notes.

use serde::{Deserialize, Deserializer, Serialize};

use crate::{has_no_number, has_no_text, is_false, known, peak};

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Track {
    pub name: String,
    /// The highest level since the line before, in dBFS. A track has none
    /// when nothing is being measured.
    #[serde(default, deserialize_with = "peak")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub peak: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub rms: Option<f64>,
    #[serde(skip_serializing_if = "has_no_number")]
    pub number: Option<u32>,
    /// What somebody plays on the channel, while it is one clear note.
    #[serde(deserialize_with = "pitch")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub pitch: Option<Pitch>,
    /// The chord that somebody plays on it, in place of a pitch.
    #[serde(deserialize_with = "known")]
    #[serde(skip_serializing_if = "Option::is_none")]
    pub chord: Option<Chord>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Chord {
    pub name: String,
    /// It has ended, or isn't sure any more.
    #[serde(default)]
    #[serde(skip_serializing_if = "is_false")]
    pub over: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Pitch {
    /// The MIDI number of the nearest note.
    pub note: u8,
    /// How far the pitch is above that note.
    pub cents: f64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub hertz: Option<f64>,
}

impl Pitch {
    /// The pitch in cents above the MIDI note 0. The cents of a line go only
    /// to the middle between two notes, so the hertz are better.
    pub fn above_zero(&self, tuner: Option<&Tuner>) -> f64 {
        let hertz = self.hertz.zip(tuner.and_then(|tuner| tuner.reference));
        let exact = hertz.map(|(hertz, a4)| 6900.0 + 1200.0 * (hertz / a4).log2());
        let named = f64::from(self.note) * 100.0 + self.cents;
        exact
            .filter(|exact| (exact - named).abs() < 100.0)
            .unwrap_or(named)
    }
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Tuner {
    pub state: String,
    /// The pitch of A4 in hertz.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reference: Option<f64>,
    /// Why the tuner can't listen, when its state is `failed`.
    #[serde(skip_serializing_if = "has_no_text")]
    pub message: Option<String>,
}

fn pitch<'de, D: Deserializer<'de>>(from: D) -> Result<Option<Pitch>, D::Error> {
    let pitch: Option<Pitch> = known(from)?;
    Ok(pitch.filter(|pitch| pitch.note < 128 && pitch.cents.abs() <= 100.))
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Instrument {
    pub name: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tracks: Vec<String>,
    #[serde(skip_serializing_if = "has_no_text")]
    pub selection: Option<String>,
    #[serde(skip_serializing_if = "has_no_text")]
    pub bank: Option<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub played_from: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub connected: Option<bool>,
    /// The recorder is saving this instrument's notes now. Older versions
    /// of control give no assurance, so a missing field means false.
    pub saving: bool,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub parts: Vec<Part>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub channels: Vec<Channel>,
}

impl Instrument {
    /// The parts that have a row.
    pub fn played(&self) -> Vec<&Part> {
        self.parts.iter().filter(|part| !part.idle).collect()
    }
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Part {
    pub number: u8,
    pub channel: u8,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub patch: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub bank: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub level: Option<u8>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub pan: Option<i8>,
    #[serde(skip_serializing_if = "is_false")]
    pub drums: bool,
    /// Nobody plays it, and the instrument has so many parts that it has no row.
    /// An older `control` never says it.
    #[serde(skip_serializing_if = "is_false")]
    pub idle: bool,
}

#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Channel {
    pub channel: u8,
    /// Key, velocity, press and release in milliseconds. A held key has no release.
    pub notes: Vec<(u8, u8, f64, Option<f64>)>,
    pub controllers: std::collections::BTreeMap<u8, u8>,
    pub bend: Option<f64>,
}

/// What a `Sequencer` plays. It has no notes while it rests, or is muted.
#[derive(Debug, Clone, PartialEq, Default, Serialize, Deserialize)]
#[serde(default)]
pub struct Sequencer {
    pub name: String,
    #[serde(skip_serializing_if = "is_false")]
    pub drums: bool,
    pub plays: Channel,
}
