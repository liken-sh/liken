//! edl prints the timeline that mpv plays for the folder of an album, or with --block the
//! presentation block of an item that plays it. local/music runs it on a workstation. The
//! timeline is the one that a Play of the album has.

use std::ffi::OsString;
use std::io::Write;
use std::path::Path;
use std::process::ExitCode;

use media_player::{album, timeline};
use serde::Serialize;

const USAGE: &str = "usage: edl [--block] <album folder>";

/// The type and the hint are always there, because a folder plays only as an item that has both.
#[derive(Serialize)]
struct Block {
    r#type: &'static str,
    hint: &'static str,
    #[serde(skip_serializing_if = "String::is_empty")]
    artist: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    album: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    year: Option<u16>,
}

fn main() -> ExitCode {
    let mut arguments: Vec<OsString> = std::env::args_os().skip(1).collect();
    let block = arguments.first().is_some_and(|first| first == "--block");
    if block {
        arguments.remove(0);
    }
    let [folder] = arguments.as_slice() else {
        eprintln!("{USAGE}");
        return ExitCode::from(2);
    };
    match print(Path::new(folder), block) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("edl: {error}");
            ExitCode::FAILURE
        }
    }
}

fn print(folder: &Path, block: bool) -> Result<(), String> {
    let files =
        album::files(folder).map_err(|error| format!("reading the album {folder:?}: {error}"))?;
    if files.is_empty() {
        return Err(format!("the album {folder:?} has no audio files"));
    }
    let text = if block {
        let tags = album::tags::of_album(&files);
        let text = |value: Vec<u8>| String::from_utf8_lossy(&value).into_owned();
        let block = Block {
            r#type: "music",
            hint: "album",
            artist: text(tags.artist),
            album: text(tags.album),
            year: (tags.year > 0).then_some(tags.year),
        };
        let mut text = serde_json::to_vec(&block).map_err(|error| error.to_string())?;
        text.push(b'\n');
        text
    } else {
        timeline::write(&files)
    };
    std::io::stdout()
        .write_all(&text)
        .map_err(|error| format!("printing: {error}"))
}
