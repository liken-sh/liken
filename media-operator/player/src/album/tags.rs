//! The tags of a music file.
//!
//! The first bytes of a file say which kind of tags this program reads, and the name of the file
//! says nothing: an ID3v2 tag at the start, the comments of FLAC, Ogg Vorbis, and Opus, and the
//! items of an MP4 file. Every other file can have an ID3v1 tag in its last bytes. So the tags of
//! a WAV file, a WMA file, and the APE tags of an MP3 file don't count, and such a track has the
//! title of its file name.

mod id3v2;
mod mp4;

use std::fs::File;
use std::io::{BufReader, Read, Seek, SeekFrom};
use std::path::{Path, PathBuf};

use lofty::config::ParseOptions;
use lofty::file::TaggedFileExt;
use lofty::probe::Probe;
use lofty::tag::{Accessor, ItemKey, Tag, TagType};

/// What the tags of a file say, without spaces at the ends. A value that no tag has is empty. An
/// ID3v1 tag doesn't say how its text is encoded, so the values are bytes.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Tags {
    pub title: Vec<u8>,
    pub artist: Vec<u8>,
    pub album: Vec<u8>,
    pub year: u16,
}

/// The tags of the first file that has any. The artist, the album, and the year are the same on
/// every track of an album.
pub fn of_album(files: &[PathBuf]) -> Tags {
    files.iter().find_map(|file| read(file)).unwrap_or_default()
}

/// A file that cannot be read has no tags.
pub fn read(path: &Path) -> Option<Tags> {
    let mut file = BufReader::new(File::open(path).ok()?);
    let mut start = [0; 11];
    file.read_exact(&mut start).ok()?;
    file.rewind().ok()?;
    match &start {
        start if start.starts_with(b"fLaC") || start.starts_with(b"OggS") => comments(file),
        start if start[4..8] == *b"ftyp" => mp4::read(&mut file),
        start if start.starts_with(b"ID3") => id3v2::read(file),
        _ => id3v1(file),
    }
}

/// Reads the comments of a FLAC, Ogg Vorbis, or Opus file.
fn comments(file: BufReader<File>) -> Option<Tags> {
    let options = ParseOptions::new()
        .read_properties(false)
        .read_cover_art(false);
    let file = Probe::new(file).options(options).guess_file_type().ok()?;
    let file = file.read().ok()?;
    let tag = file.tag(TagType::VorbisComments)?;
    Some(Tags {
        title: comment(tag, ItemKey::TrackTitle),
        artist: comment(tag, ItemKey::TrackArtist),
        album: comment(tag, ItemKey::AlbumTitle),
        year: tag.date().map_or(0, |date| date.year),
    })
}

/// Of several comments with one name, the last one counts.
fn comment(tag: &Tag, key: ItemKey) -> Vec<u8> {
    let last = tag.get_strings(key).last().unwrap_or_default();
    trim(last.as_bytes()).to_vec()
}

/// Reads the tag of 128 bytes at the end of a file: `TAG`, 30 bytes each for the title, the
/// artist, and the album, and 4 for the year. Zeros or spaces fill the rest of each field.
fn id3v1(mut file: impl Read + Seek) -> Option<Tags> {
    let mut tag = [0; 128];
    file.seek(SeekFrom::End(-128)).ok()?;
    file.read_exact(&mut tag).ok()?;
    let fields = tag.strip_prefix(b"TAG")?;
    let field = |from: usize, length: usize| {
        let field = &fields[from..from + length];
        let zeros = |bytes: &mut dyn Iterator<Item = &u8>| bytes.take_while(|&&b| b == 0).count();
        let (start, end) = (zeros(&mut field.iter()), zeros(&mut field.iter().rev()));
        trim(field.get(start..length - end).unwrap_or_default()).to_vec()
    };
    Some(Tags {
        title: field(0, 30),
        artist: field(30, 30),
        album: field(60, 30),
        year: number(&field(90, 4)),
    })
}

/// A text that is no number gives 0.
fn number(text: &[u8]) -> u16 {
    std::str::from_utf8(text)
        .ok()
        .and_then(|text| text.parse().ok())
        .unwrap_or(0)
}

/// A text without the spaces at its ends. Text in UTF-8 can have spaces of other scripts too, and
/// a byte that is not UTF-8 is no space.
pub fn trim(text: &[u8]) -> &[u8] {
    let start = text.utf8_chunks().next().map_or(0, |chunk| {
        chunk.valid().len() - chunk.valid().trim_start().len()
    });
    let text = &text[start..];
    let end = text.utf8_chunks().last().map_or(0, |chunk| {
        if chunk.invalid().is_empty() {
            chunk.valid().len() - chunk.valid().trim_end().len()
        } else {
            0
        }
    });
    &text[..text.len() - end]
}
