//! What the archive says about a session without its audio: `session.yaml`, and
//! the levels of each second in `overview.jsonl`.

use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use serde::Deserialize;

/// A number that is longer than any session, so that a broken line doesn't take
/// the memory.
const MOST_SECONDS: usize = 1 << 20;

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Summary {
    #[serde(default)]
    pub sample_rate: u32,
    #[serde(default)]
    pub frames: u64,
    pub tracks: Vec<Named>,
}

#[derive(Debug, Deserialize)]
pub struct Named {
    pub name: String,
}

#[derive(Deserialize)]
struct Entry {
    tracks: Option<Second>,
}

#[derive(Deserialize)]
struct Second {
    second: usize,
    peaks: Vec<Option<f64>>,
}

/// The highest level of each track in a second, in dBFS, in the order of the
/// summary's tracks.
pub type Levels = BTreeMap<usize, Vec<Option<f64>>>;

pub fn summary(directory: &Path) -> Option<Summary> {
    let yaml = fs::read(directory.join("session.yaml")).ok()?;
    serde_yaml_ng::from_slice(&yaml).ok()
}

/// The levels, which are empty for a session without an overview.
pub fn levels(directory: &Path) -> Levels {
    let lines = fs::read_to_string(directory.join("overview.jsonl")).unwrap_or_default();
    // The last line can be cut off.
    let entries = lines
        .lines()
        .filter_map(|line| serde_json::from_str::<Entry>(line).ok());
    // A later line for a second replaces the earlier one.
    entries
        .filter_map(|entry| entry.tracks)
        .filter(|tracks| tracks.second < MOST_SECONDS)
        .map(|tracks| (tracks.second, tracks.peaks))
        .collect()
}
