//! The title of a track.

use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use super::tags;

/// The title in the track's tag. Without one it is the name of the file without its extension
/// and its number, because programs that copy a disc name each file for its track. A title has the
/// bytes of the tag or of the name, which are not always UTF-8.
pub fn of(file: &Path) -> Vec<u8> {
    let title = tags::read(file).map_or(Vec::new(), |tags| tags.title);
    if !title.is_empty() {
        return flatten(&title);
    }
    let name = file.file_stem().unwrap_or_default();
    flatten(without_number(name.as_bytes()))
}

/// A name without the number of the track at its start, such as `01 - ` or `02.`. A number that
/// no dash, dot, or underscore follows is a part of the title.
fn without_number(name: &[u8]) -> &[u8] {
    let after = |text: &'_ [u8], skip: fn(&u8) -> bool| text.iter().take_while(|b| skip(b)).count();
    let digits = after(name, u8::is_ascii_digit);
    let rest = &name[digits..];
    let rest = &rest[after(rest, u8::is_ascii_whitespace)..];
    match rest {
        [b'-' | b'.' | b'_', title @ ..] if digits > 0 => {
            &title[after(title, u8::is_ascii_whitespace)..]
        }
        _ => name,
    }
}

/// Puts one space in the place of each run of control characters. A timeline has one line for
/// each track, so a line break in a title would end the line too early.
fn flatten(title: &[u8]) -> Vec<u8> {
    let mut text = Vec::with_capacity(title.len());
    for run in title.chunk_by(|a, b| a.is_ascii_control() == b.is_ascii_control()) {
        if run[0].is_ascii_control() {
            text.push(b' ');
        } else {
            text.extend_from_slice(run);
        }
    }
    tags::trim(&text).to_vec()
}
