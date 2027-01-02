//! The text subtitles of a video: their cues, and the quiet stretches between them.

pub mod cues;
pub mod pictures;
pub mod quiet;
pub mod tracks;

use std::fs::File;
use std::io::{self, Read};
use std::path::Path;

use serde::{Deserialize, Serialize};

/// A part of a video, in milliseconds.
#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
#[serde(default)]
pub struct Span {
    pub start: i64,
    pub end: i64,
}

/// The subtitle files whose cues the programs read. Each is text with a start and an end on every
/// cue. A file of pictures, such as `.sup`, has no words to tell a song from a spoken line.
const TEXT_EXTENSIONS: [&str; 4] = [".ass", ".srt", ".ssa", ".vtt"];

pub fn is_text_subtitle(name: &str) -> bool {
    TEXT_EXTENSIONS.contains(&extension(name).as_str())
}

/// The part of a name from its last dot, in lower case.
fn extension(name: &str) -> String {
    let name = name.rsplit('/').next().unwrap_or_default();
    name.rfind('.')
        .map(|dot| name[dot..].to_lowercase())
        .unwrap_or_default()
}

/// The condition for a text subtitle file in a query of the table of files.
pub fn text_subtitle_condition() -> String {
    let conditions = TEXT_EXTENSIONS.map(|extension| format!("lower(path) LIKE '%{extension}'"));
    format!("({})", conditions.join(" OR "))
}

/// The most of a subtitle file that a program reads. The subtitles of a film are well under a
/// megabyte, so a larger file is something else.
const LARGEST_FILE: u64 = 8 << 20;

pub fn read_file(path: &Path) -> io::Result<Vec<u8>> {
    let mut data = Vec::new();
    File::open(path)?
        .take(LARGEST_FILE)
        .read_to_end(&mut data)?;
    Ok(data)
}
