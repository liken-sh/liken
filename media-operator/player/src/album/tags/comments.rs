//! The comments of a FLAC, Ogg Vorbis, or Opus file: a list of `name=value`, where the case of a
//! name doesn't count. Of several comments with one name, the last one counts.
//!
//! One damaged part makes all of them unreadable, also a picture, which this program doesn't use.
//! A picture can have many megabytes, so this program reads past it and keeps none of it.

mod ogg;

use std::io::{BufReader, Read, Seek};

pub use ogg::read as ogg;

use super::{Tags, number, take, trim};

/// The blocks of a FLAC file that this program reads.
const COMMENTS: u8 = 4;
const PICTURE: u8 = 6;

/// The last kind of picture that the standard has.
const LAST_KIND: u8 = 0x14;

/// Longer than the name of any comment that this program uses, with its `=`.
const NAME: u32 = 32;

/// Reads a FLAC file: a list of blocks that each have a type and a size. The highest bit of the
/// type marks the last block before the sound.
pub fn flac<File: Read + Seek>(file: &mut BufReader<File>) -> Option<Tags> {
    let mut comments = Comments::default();
    take(file, 4)?;
    loop {
        let header = take(file, 4)?;
        match header[0] & 0x7f {
            COMMENTS => comments.read(file)?,
            PICTURE => picture(file)?,
            _ => {
                let size = u32::from_be_bytes([0, header[1], header[2], header[3]]);
                file.seek_relative(size.into()).ok()?;
            }
        }
        if header[0] & 0x80 != 0 {
            return Some(comments.tags());
        }
    }
}

/// The comments that this program uses, and whether the last picture among them can be read.
#[derive(Default)]
struct Comments {
    title: Vec<u8>,
    artist: Vec<u8>,
    album: Vec<u8>,
    date: Vec<u8>,
    year: Vec<u8>,
    has_broken_picture: bool,
}

impl Comments {
    /// Reads the name of the program that wrote the list, and the list.
    fn read(&mut self, file: &mut impl Read) -> Option<()> {
        let length = |file: &mut _| {
            let length = take(file, 4)?.try_into().ok()?;
            Some(u32::from_le_bytes(length))
        };
        let program = length(file)?;
        skip(file, program)?;
        for _ in 0..length(file)? {
            let size = length(file)?;
            self.add(file, size)?;
        }
        (!self.has_broken_picture).then_some(())
    }

    /// Reads one comment, which has to have a `=`.
    fn add(&mut self, file: &mut impl Read, size: u32) -> Option<()> {
        let mut start = take(file, size.min(NAME).into())?;
        let rest = size - size.min(NAME);
        let Some(sign) = start.iter().position(|&byte| byte == b'=') else {
            let mut has_sign = false;
            pass(file, rest, |bytes| has_sign |= bytes.contains(&b'='))?;
            return has_sign.then_some(());
        };
        let value = start.split_off(sign + 1);
        start.truncate(sign);
        let field = match start.to_ascii_lowercase().as_slice() {
            b"title" => &mut self.title,
            b"artist" => &mut self.artist,
            b"album" => &mut self.album,
            b"date" => &mut self.date,
            b"year" => &mut self.year,
            b"metadata_block_picture" => {
                let mut picture = Base64::default();
                picture.add(&value);
                pass(file, rest, |bytes| picture.add(bytes))?;
                self.has_broken_picture = !picture.is_whole();
                return Some(());
            }
            _ => return skip(file, rest),
        };
        *field = value;
        field.extend(take(file, rest.into())?);
        Some(())
    }

    fn tags(&self) -> Tags {
        // The first four digits of a date are the year. Some files have only a year.
        let date = trim(&self.date);
        let year = if date.is_empty() {
            trim(&self.year)
        } else {
            date
        };
        Tags {
            title: trim(&self.title).to_vec(),
            artist: trim(&self.artist).to_vec(),
            album: trim(&self.album).to_vec(),
            year: number(year.get(..4).unwrap_or_default()),
        }
    }
}

/// Reads past a picture: its kind, two texts, four numbers, and its data.
fn picture(file: &mut impl Read) -> Option<()> {
    let number = |file: &mut _| {
        let number = take(file, 4)?.try_into().ok()?;
        Some(u32::from_be_bytes(number))
    };
    if number(file)? & 0xff > LAST_KIND.into() {
        return None;
    }
    for numbers_before in [0, 0, 16] {
        skip(file, numbers_before)?;
        let length = number(file)?;
        skip(file, length)?;
    }
    Some(())
}

/// Gives the next bytes of a file to `see`, one part after the other. A file that has fewer bytes
/// is damaged.
fn pass(file: &mut impl Read, count: u32, mut see: impl FnMut(&[u8])) -> Option<()> {
    let mut part = [0; 4096];
    let mut left = count as usize;
    while left > 0 {
        let size = left.min(part.len());
        file.read_exact(&mut part[..size]).ok()?;
        see(&part[..size]);
        left -= size;
    }
    Some(())
}

fn skip(file: &mut impl Read, count: u32) -> Option<()> {
    pass(file, count, |_| {})
}

/// A picture in a comment is in base64, in groups of four signs. Line breaks don't count, and only
/// the last group can have one or two `=` at its end.
#[derive(Default)]
struct Base64 {
    signs: usize,
    ends: usize,
    is_broken: bool,
}

impl Base64 {
    fn add(&mut self, text: &[u8]) {
        for byte in text {
            match byte {
                b'\r' | b'\n' => continue,
                b'=' => self.ends += 1,
                b'+' | b'/' | b'0'..=b'9' | b'A'..=b'Z' | b'a'..=b'z' if self.ends == 0 => {}
                _ => self.is_broken = true,
            }
            self.signs += 1;
        }
    }

    fn is_whole(&self) -> bool {
        !self.is_broken && self.ends <= 2 && self.signs.is_multiple_of(4)
    }
}
