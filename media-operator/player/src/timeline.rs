//! mpv's EDL format, version 0. An album plays as one timeline, which mpv reads as one
//! entry of the playlist with one chapter for each track, so the chapter keys of a remote
//! skip between tracks.

use std::os::unix::ffi::OsStrExt;
use std::path::PathBuf;

use crate::album::title;

const HEADER: &str = "# mpv EDL v0";

/// The text of a timeline: the header, and then a line for each file with its path and its
/// title, which mpv uses as the name of the chapter.
pub fn write(files: &[PathBuf]) -> Vec<u8> {
    let mut text = format!("{HEADER}\n").into_bytes();
    for file in files {
        quote(&mut text, file.as_os_str().as_bytes());
        text.extend_from_slice(b",title=");
        quote(&mut text, &title::of(file));
        text.push(b'\n');
    }
    text
}

/// Writes a value as `%<length>%<value>`, with the length in bytes. Each value is written
/// so, because a name or a title can have a comma, an equals sign, or a percent sign.
fn quote(text: &mut Vec<u8>, value: &[u8]) {
    text.extend_from_slice(format!("%{}%", value.len()).as_bytes());
    text.extend_from_slice(value);
}
