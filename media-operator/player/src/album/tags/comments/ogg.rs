//! The pages of an Ogg file. Each page has parts of the packets of one stream, and a packet that is
//! longer than its page goes on in the next page of its stream.

use std::collections::BTreeMap;
use std::io::{self, Read};

use super::{Comments, Tags, take};

/// What the packet with the comments starts with, in Vorbis and in Opus.
const STARTS: [&[u8]; 2] = [b"\x03vorbis", b"OpusTags"];

/// Reads the comments of the first stream that has some.
pub fn read(file: &mut impl Read) -> Option<Tags> {
    let mut pages = Pages {
        file,
        streams: BTreeMap::new(),
    };
    loop {
        let page = pages.next()?;
        let mut data = page.data.as_slice();
        let mut is_start = page.is_start;
        for (index, &length) in page.lengths.iter().enumerate() {
            // A part of 255 bytes is not the last one of its packet, so the first part has all
            // of the start.
            let part = &data[..length.into()];
            let start = STARTS.iter().find(|start| part.starts_with(start));
            if let Some(start) = start.filter(|_| is_start) {
                let (size, ends) = packet(&page.lengths[index..]);
                let mut packet = Packet {
                    stream: page.stream,
                    part: data[start.len()..size].to_vec(),
                    done: 0,
                    ends,
                    pages,
                };
                let mut comments = Comments::default();
                comments.read(&mut packet)?;
                // The rest of the packet can be damaged too.
                io::copy(&mut packet, &mut io::sink()).ok()?;
                return Some(comments.tags());
            }
            data = &data[length.into()..];
            is_start = length < 255;
        }
    }
}

/// The size of the packet that the first of these lengths belongs to, as far as it is on this
/// page, and whether it ends here.
fn packet(lengths: &[u8]) -> (usize, bool) {
    let full = lengths.iter().take_while(|&&length| length == 255).count();
    let last = lengths.get(full);
    (
        full * 255 + last.map_or(0, |&length| length.into()),
        last.is_some(),
    )
}

struct Page {
    stream: [u8; 4],
    /// Whether the first part is the start of a packet.
    is_start: bool,
    lengths: Vec<u8>,
    data: Vec<u8>,
}

struct Pages<'a, File> {
    file: &'a mut File,
    /// Each stream with a page so far, and whether its last packet goes on.
    streams: BTreeMap<[u8; 4], bool>,
}

impl<File: Read> Pages<'_, File> {
    /// The next page, or nothing when it is damaged or the file ends.
    fn next(&mut self) -> Option<Page> {
        let header = take(self.file, 27)?;
        let lengths = take(self.file, header[26].into())?;
        let size = lengths.iter().map(|&length| u64::from(length)).sum();
        let data = take(self.file, size)?;
        if !header.starts_with(b"OggS") || !is_intact(&header, &[&lengths, &data]) {
            return None;
        }
        let stream = header[14..18].try_into().ok()?;
        let before = self.streams.get(&stream).copied();
        let goes_on = header[5] & 1 != 0;
        let is_start = if goes_on { !before? } else { true };
        let is_open = match lengths.last() {
            Some(&last) => last == 255,
            None => !is_start,
        };
        self.streams.insert(stream, is_open);
        Some(Page {
            stream,
            is_start,
            lengths,
            data,
        })
    }
}

/// Whether a page has the checksum that its header says. The checksum itself counts as zeros.
fn is_intact(header: &[u8], rest: &[&[u8]]) -> bool {
    let parts = [&header[..22], &[0; 4], &header[26..]];
    let bytes = parts.iter().chain(rest).copied().flatten();
    let sum = bytes.fold(0, |sum: u32, &byte| {
        let [first, ..] = sum.to_be_bytes();
        sum << 8 ^ SUMS[usize::from(first ^ byte)]
    });
    header[22..26] == sum.to_le_bytes()
}

/// The checksum of each single byte: a CRC of 32 bits with the polynomial of Ogg.
const SUMS: [u32; 256] = {
    let mut sums = [0; 256];
    let mut byte = 0;
    while byte < 256 {
        let mut sum = (byte as u32) << 24;
        let mut bit = 0;
        while bit < 8 {
            sum = sum << 1 ^ if sum >> 31 == 1 { 0x04c1_1db7 } else { 0 };
            bit += 1;
        }
        sums[byte] = sum;
        byte += 1;
    }
    sums
};

/// Reads one packet, and holds only the part of it that is on the current page.
struct Packet<'a, File> {
    pages: Pages<'a, File>,
    stream: [u8; 4],
    part: Vec<u8>,
    done: usize,
    /// Whether the packet ends on the current page.
    ends: bool,
}

impl<File: Read> Read for Packet<'_, File> {
    fn read(&mut self, space: &mut [u8]) -> io::Result<usize> {
        while self.done == self.part.len() && !self.ends {
            let page = self.pages.next().ok_or(io::ErrorKind::InvalidData)?;
            if page.stream != self.stream {
                continue;
            }
            // Another packet starts, so the end of this one is lost.
            if page.is_start {
                return Err(io::ErrorKind::InvalidData.into());
            }
            let (size, ends) = packet(&page.lengths);
            self.part = page.data;
            self.part.truncate(size);
            (self.done, self.ends) = (0, ends);
        }
        let read = (&self.part[self.done..]).read(space)?;
        self.done += read;
        Ok(read)
    }
}
