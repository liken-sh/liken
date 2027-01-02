//! The items of an MP4 file. The file is a list of atoms, which each have a size and a name, and
//! some atoms have other atoms in them.
//!
//! One item that cannot be read makes all of them unreadable.

use std::fs::File;
use std::io::{BufReader, Read};

use super::{Tags, number, trim};

/// The atoms that are items with a value. An atom named `----` has the name of its item in it.
const ITEMS: [&[u8]; 19] = [
    b"\xa9alb", b"\xa9art", b"\xa9ART", b"aART", b"\xa9day", b"\xa9nam", b"\xa9gen", b"trkn",
    b"\xa9wrt", b"\xa9too", b"cprt", b"covr", b"\xa9grp", b"keyw", b"\xa9lyr", b"\xa9cmt", b"tmpo",
    b"cpil", b"disk",
];

/// The programs whose `----` atoms count.
const PROGRAMS: [&[u8]; 3] = [
    b"com.apple.iTunes",
    b"com.mixedinkey.mixedinkey",
    b"com.serato.dj",
];

const PNG: &[u8] = b"\x89PNG\r\n\x1a\n";

/// Reads the items of a file. An atom of 64 bits, which a file of more than 4 GB can have, ends
/// the search.
pub fn read(file: &mut BufReader<File>) -> Option<Tags> {
    let mut tags = Tags::default();
    while let Some((size, name)) = header(file)? {
        let (name, value) = match &name {
            // The atoms in these follow as if they stood beside them.
            b"moov" | b"udta" | b"ilst" => continue,
            b"meta" => {
                take(file, 4)?;
                continue;
            }
            b"----" => match custom(file, size)? {
                Some((name, value)) => (name, Some(value)),
                // The reader is past the atom already, and skips as many bytes again. So an
                // item after the note of an unknown program can be lost.
                None => {
                    skip(file, size)?;
                    continue;
                }
            },
            name if ITEMS.contains(&name.as_slice()) => {
                let data = take(file, size.wrapping_sub(8))?;
                (name.to_vec(), value(name, &data)?)
            }
            _ => {
                skip(file, size)?;
                continue;
            }
        };
        if matches!(name.as_slice(), b"trkn" | b"disk") && value.as_ref()?.len() < 6 {
            return None;
        }
        let text = trim(&value.unwrap_or_default()).to_vec();
        match name.as_slice() {
            b"\xa9nam" => tags.title = text,
            b"\xa9art" | b"\xa9ART" => tags.artist = text,
            b"\xa9alb" => tags.album = text,
            b"\xa9day" => tags.year = text.get(..4).map_or(0, number),
            _ => {}
        }
    }
    Some(tags)
}

/// The size and the name of the next atom, or nothing at the end of the file.
fn header(file: &mut BufReader<File>) -> Option<Option<(u32, [u8; 4])>> {
    let mut header = Vec::new();
    file.take(8).read_to_end(&mut header).ok()?;
    match header.as_slice() {
        [] | [_, _, _, _] => Some(None),
        &[a, b, c, d, ref name @ ..] => Some(Some((
            u32::from_be_bytes([a, b, c, d]),
            name.try_into().ok()?,
        ))),
        _ => None,
    }
}

fn take(file: &mut BufReader<File>, count: u32) -> Option<Vec<u8>> {
    let mut bytes = Vec::new();
    let read = file.take(count.into()).read_to_end(&mut bytes).ok()?;
    (read as u64 == u64::from(count)).then_some(bytes)
}

/// Skips the atom whose header was read. The size includes the header.
fn skip(file: &mut BufReader<File>, size: u32) -> Option<()> {
    file.seek_relative(size.wrapping_sub(8).into()).ok()
}

/// The value of an item, without the header of its `data` atom: a size, a name, the class of the
/// value, and a language. An item can have several of those atoms, and the value of the first one
/// includes all that follow. A value that is no text is empty, except for the numbers of a track.
fn value(name: &[u8], data: &[u8]) -> Option<Option<Vec<u8>>> {
    let class = data.get(9..12)?;
    let value = data.get(16..)?;
    match class {
        b"\0\0\0" | b"\0\0\x01" | b"\0\0\x0d" | b"\0\0\x0e" | b"\0\0\x15"
            if name == b"trkn" || name == b"disk" =>
        {
            Some(Some(value.to_vec()))
        }
        b"\0\0\x01" => Some(Some(value.to_vec())),
        // A class of 0 means that the name gives the kind, and only a picture can have it.
        b"\0\0\0" if name == b"covr" && value.starts_with(PNG) => Some(None),
        b"\0\0\x15" if value.is_empty() => None,
        b"\0\0\x0d" | b"\0\0\x0e" | b"\0\0\x15" => Some(None),
        _ => None,
    }
}

/// The name and the value of the item in a `----` atom, which has an atom for the program that
/// wrote it, one for the name, and one for each value. Without one of them it is no item.
fn custom(file: &mut BufReader<File>, mut size: u32) -> Option<Option<(Vec<u8>, Vec<u8>)>> {
    let (mut program, mut name, mut values) = (Vec::new(), Vec::new(), Vec::new());
    while size > 8 {
        let (length, part) = header(file)??;
        size = size.checked_sub(length)?;
        let data = take(file, length.wrapping_sub(8))?;
        let data = data.get(4..)?.to_vec();
        match &part {
            b"mean" => program = data,
            b"name" => name = data,
            b"data" => values.push(data),
            _ => {}
        }
    }
    if size != 8 {
        return None;
    }
    let known = PROGRAMS.contains(&program.as_slice());
    Some((known && !name.is_empty() && !values.is_empty()).then(|| (name, values.join(&b';'))))
}
