//! The recorder's past seconds from `GET /overview`, with markers from control.
//! Unlike the stream's note timestamps, all times here are session offsets.

use serde::Deserialize;

// A twelve-hour session has up to 43,200 seconds for every channel.
// Fixed-length slices release the parser's spare capacity before merge.
pub type Keys = Box<[(u8, f32)]>;

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Overview {
    pub session: String,
    pub from: u64,
    pub tracks: Vec<Track>,
    pub instruments: Vec<Instrument>,
    pub gaps: Vec<(f64, f64)>,
    pub markers: Vec<Marker>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Track {
    pub name: String,
    pub peaks: Box<[Option<f64>]>,
    pub means: Box<[Option<f64>]>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Instrument {
    pub name: String,
    pub channels: Vec<Channel>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Channel {
    pub channel: u8,
    /// Second of the session, with milliseconds down for each key.
    pub seconds: Box<[(u64, Keys)]>,
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(default)]
pub struct Marker {
    pub seconds: f64,
    pub label: String,
}
