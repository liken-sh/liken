//! mp4. The moov box lists the place, the length, and the time of every sample of every track
//! (ISO/IEC 14496-12, section 8). So a text track needs one small read for each line.

use super::budget::LARGEST_BLOCK;
use super::text::{Format, terminated};
use super::{Block, Error, MOST_HOURS, Miss, Payload, Source, Track, damaged};

/// The longest header of a box: its size, its name, and a size of 64 bits where the first one is 1.
const BOX_HEADER: usize = 16;
/// How many boxes there can be before moov, which some muxers write last.
const MOST_BOXES: usize = 1024;

pub fn is_mp4(magic: &[u8]) -> bool {
    magic.get(4..8) == Some(b"ftyp")
}

pub struct Mp4<'a> {
    source: Source<'a>,
    /// Every sample of each text track.
    tracks: Vec<Vec<Block>>,
}

impl<'a> Mp4<'a> {
    pub fn open(source: Source<'a>) -> Result<(Vec<Track>, Self), Error> {
        let mut held = Self {
            source,
            tracks: Vec::new(),
        };
        let moov = held.read_moov()?;
        let movie_scale = boxes(&moov)
            .filter(|(name, _)| name == b"mvhd")
            .last()
            .map_or(0, |(_, data)| timescale(data).0);
        let mut tracks = Vec::new();
        for (_, data) in boxes(&moov).filter(|(name, _)| name == b"trak") {
            let Some((track, samples)) = held.text_track(data, movie_scale.into()) else {
                continue;
            };
            held.source.budget.take_track()?;
            tracks.push(Track {
                at: held.tracks.len(),
                ..track
            });
            held.tracks.push(samples);
        }
        Ok((tracks, held))
    }

    fn read_moov(&mut self) -> Result<Vec<u8>, Error> {
        let mut at = 0;
        for _ in 0..MOST_BOXES {
            let opening = self.source.up_to(at, BOX_HEADER as i64)?;
            let Some(header) = Header::at(&opening) else {
                break;
            };
            if header.name == *b"moov" {
                self.source.budget.take_index(header.size)?;
                return self.source.exactly(
                    at + header.length as i64,
                    header.size as i64 - header.length as i64,
                );
            }
            at = self.source.offset(at, header.size);
        }
        Err(damaged("it has no moov box").into())
    }

    pub fn blocks(&self, track: &Track) -> &[Block] {
        &self.tracks[track.at]
    }

    pub fn read(&self, block: Block) -> Result<Payload, Error> {
        if block.size > LARGEST_BLOCK as i64 {
            return Err(damaged(format!("a sample of {} bytes", block.size)).into());
        }
        self.source.budget.take_payload(block.size as usize)?;
        let data = self.source.exactly(block.at, block.size)?;
        Ok(Payload {
            start: block.start,
            end: block.end,
            data,
        })
    }

    /// A trak box as a text track with its samples. None for any other track. A text track with
    /// damaged tables says so, and has no samples.
    fn text_track(&mut self, trak: &[u8], movie_scale: u64) -> Option<(Track, Vec<Block>)> {
        let media = box_named(trak, b"mdia");
        let tables = box_named(box_named(media, b"minf"), b"stbl");
        // tx3g is the timed text of 3GPP, and text is that of QuickTime.
        if !matches!(box_named(tables, b"stsd").get(12..16)?, b"tx3g" | b"text") {
            return None;
        }
        let header = box_named(media, b"mdhd");
        let (scale, after) = timescale(header);
        let mut track = Track {
            language: header
                .get(after..)
                .and_then(<[u8]>::first_chunk)
                .map(packed_language)
                .unwrap_or_default(),
            name: terminated(box_named(box_named(trak, b"udta"), b"name")),
            format: Format::Timed,
            ..Track::default()
        };
        if scale == 0 {
            track.miss = Some(damaged("a text track with no time scale"));
            return Some((track, Vec::new()));
        }
        let scale = u64::from(scale);
        let samples = match self.samples(tables, scale, edit_shift(trak, scale, movie_scale)) {
            Ok(samples) => samples,
            Err(miss) => {
                track.miss = Some(miss);
                return Some((track, Vec::new()));
            }
        };
        track.cues = samples.len();
        track.miss = samples.is_empty().then_some(Miss::NoIndex);
        Some((track, samples))
    }

    /// Every sample of a track: its time from stts, its length from stsz, and its place from the
    /// chunks of stsc and stco. A sample after the end of a table isn't in the list, so a damaged
    /// table gives a shorter track. A damaged track keeps what it took of the budget, because the
    /// work is done, and a file can have hundreds of them.
    fn samples(&mut self, tables: &[u8], scale: u64, shift: i64) -> Result<Vec<Block>, Miss> {
        let sizes = box_named(tables, b"stsz");
        if sizes.len() < 12 {
            return Ok(Vec::new());
        }
        let mut samples = self.times(tables, scale, shift)?;
        let same = u32_at(sizes, 4);
        let lengths = Table::of(sizes, 8, 4);
        let (mut chunks, mut is_wide) = (Table::of(box_named(tables, b"stco"), 4, 4), false);
        if chunks.count == 0 {
            (chunks, is_wide) = (Table::of(box_named(tables, b"co64"), 4, 8), true);
        }
        let runs = Table::of(box_named(tables, b"stsc"), 4, 12);
        let (mut placed, mut run) = (0, 0);
        'chunks: for chunk in 0..chunks.count {
            // A run is from its first chunk, counted from 1, to the one before the next run.
            while run + 1 < runs.count && u64::from(runs.field(run + 1, 0)) <= chunk as u64 + 1 {
                run += 1;
            }
            if run >= runs.count {
                break;
            }
            let place = if is_wide {
                chunks.wide_field(chunk, 0)
            } else {
                chunks.field(chunk, 0).into()
            };
            let mut at = self.source.offset(0, place);
            for _ in 0..runs.field(run, 1) {
                if placed == samples.len() || (same == 0 && placed >= lengths.count) {
                    break 'chunks;
                }
                let length = if same == 0 {
                    lengths.field(placed, 0)
                } else {
                    same
                };
                samples[placed].at = at;
                samples[placed].size = length.into();
                at = self.source.offset(at, length.into());
                placed += 1;
            }
        }
        samples.truncate(placed);
        Ok(samples)
    }

    /// A block for every sample, with its times.
    fn times(&mut self, tables: &[u8], scale: u64, shift: i64) -> Result<Vec<Block>, Miss> {
        let mut samples = Vec::new();
        let mut when = 0_u64;
        let times = Table::of(box_named(tables, b"stts"), 4, 8);
        for entry in 0..times.count {
            let more = times.field(entry, 0) as usize;
            let length = u64::from(times.field(entry, 1));
            self.source.budget.take_cues(samples.len(), more)?;
            samples.reserve_exact(more);
            for _ in 0..more {
                let edges = (
                    milliseconds(when, scale),
                    milliseconds(when + length, scale),
                );
                let (Some(start), Some(end)) = edges else {
                    return Err(damaged(format!("a sample at tick {when}")));
                };
                samples.push(Block {
                    start: (start + shift).max(0),
                    end: (end + shift).max(0),
                    ..Block::default()
                });
                when += length;
            }
        }
        Ok(samples)
    }
}

/// The start of a box.
struct Header {
    name: [u8; 4],
    /// The size with the header. A size of 0 is a box up to the end of the file, which only the last
    /// one can have. Nothing here reads such a box.
    size: u64,
    length: usize,
}

impl Header {
    fn at(data: &[u8]) -> Option<Self> {
        let name = *data.get(4..)?.first_chunk()?;
        let (size, length) = match u32_at(data, 0) {
            1 => (
                u64::from_be_bytes(*data.get(8..)?.first_chunk()?),
                BOX_HEADER,
            ),
            size => (size.into(), 8),
        };
        (size >= length as u64).then_some(Self { name, size, length })
    }
}

/// The boxes in some data, with their names. One that doesn't fit ends the list.
fn boxes(mut data: &[u8]) -> impl Iterator<Item = ([u8; 4], &[u8])> {
    std::iter::from_fn(move || {
        let header = Header::at(data)?;
        let size = usize::try_from(header.size)
            .ok()
            .filter(|size| *size <= data.len())?;
        let (own, after) = data.split_at(size);
        data = after;
        Some((header.name, &own[header.length..]))
    })
}

/// The data of the first box with a name, and nothing where there is none.
fn box_named<'d>(data: &'d [u8], name: &[u8; 4]) -> &'d [u8] {
    boxes(data)
        .find(|(held, _)| held == name)
        .map(|(_, data)| data)
        .unwrap_or_default()
}

/// A number of 32 bits. The caller knows that the data has it.
fn u32_at(data: &[u8], at: usize) -> u32 {
    u32::from_be_bytes([data[at], data[at + 1], data[at + 2], data[at + 3]])
}

/// A box that is a table: a count, and then entries of one width.
#[derive(Default)]
struct Table<'d> {
    entries: &'d [u8],
    width: usize,
    count: usize,
}

impl<'d> Table<'d> {
    /// The table whose count is at an offset. There are never more entries than the box has room
    /// for.
    fn of(data: &'d [u8], at: usize, width: usize) -> Self {
        let Some(entries) = data.get(at + 4..) else {
            return Self::default();
        };
        let count = (u32_at(data, at) as usize).min(entries.len() / width);
        Self {
            entries,
            width,
            count,
        }
    }

    /// A field of 32 bits of an entry.
    fn field(&self, entry: usize, field: usize) -> u32 {
        u32_at(self.entries, entry * self.width + field * 4)
    }

    /// The field and the one after it as one number.
    fn wide_field(&self, entry: usize, field: usize) -> u64 {
        u64::from(self.field(entry, field)) << 32 | u64::from(self.field(entry, field + 1))
    }
}

/// The ticks in a second of an mvhd or an mdhd box, and where the field after the duration is. Both
/// are 0 for a box that is too short.
fn timescale(data: &[u8]) -> (u32, usize) {
    let (at, after) = if data.first() == Some(&1) {
        (20, 32)
    } else {
        (12, 20)
    };
    if data.len() < after {
        return (0, 0);
    }
    (u32_at(data, at), after)
}

/// The language of an mdhd box: three letters with five bits each. An old language code of the
/// Macintosh is no language.
fn packed_language(packed: &[u8; 2]) -> String {
    let packed = u16::from_be_bytes(*packed);
    let letters = [10, 5, 0].map(|bits| (packed >> bits & 31) as u8 + b'a' - 1);
    let are_letters = letters.iter().all(u8::is_ascii_lowercase);
    if are_letters {
        letters.map(char::from).iter().collect()
    } else {
        String::new()
    }
}

/// How many milliseconds the edit list moves the samples. An empty edit at the start holds the track
/// back, and the first real one can start after the first sample. A longer list plays the parts in
/// another order, which this doesn't follow.
fn edit_shift(trak: &[u8], scale: u64, movie_scale: u64) -> i64 {
    let list = box_named(box_named(trak, b"edts"), b"elst");
    if list.is_empty() || movie_scale == 0 {
        return 0;
    }
    // Version 1 has fields of 64 bits.
    let is_wide = list[0] == 1;
    let edits = Table::of(list, 4, if is_wide { 20 } else { 12 });
    let mut shift = 0;
    for edit in 0..edits.count.min(2) {
        let (length, start) = if is_wide {
            (edits.wide_field(edit, 0), edits.wide_field(edit, 2) as i64)
        } else {
            (
                edits.field(edit, 0).into(),
                i64::from(edits.field(edit, 1) as i32),
            )
        };
        if start != -1 {
            return shift - milliseconds(start.max(0) as u64, scale).unwrap_or_default();
        }
        shift += milliseconds(length, movie_scale).unwrap_or_default();
    }
    shift
}

/// A time of so many ticks, in milliseconds. None for a time that no video has.
fn milliseconds(ticks: u64, scale: u64) -> Option<i64> {
    let is_time = ticks <= u64::MAX / 1000 && ticks.checked_div(scale)? <= MOST_HOURS * 3600;
    is_time.then(|| (ticks * 1000 / scale) as i64)
}
