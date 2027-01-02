//! Matroska. mkvmerge and FFmpeg write a cue for every block of a subtitle track, with the place of
//! the block's cluster and the place of the block in the cluster. So this reads the head of the
//! segment, the Cues, and then each block.

use std::borrow::Cow;
use std::collections::HashMap;
use std::io::Read;
use std::sync::atomic::{AtomicI64, Ordering};

use flate2::read::ZlibDecoder;

use super::budget::{Budget, LARGEST_BLOCK};
use super::ebml::{Header, elements, number, variable};
use super::text::{Format, terminated};
use super::{Block, Error, Miss, Payload, Source, Track, damaged, milliseconds};

/// The ids of the elements (RFC 9559, section 5).
mod id {
    pub const EBML: u64 = 0x1A45_DFA3;
    pub const SEGMENT: u64 = 0x1853_8067;
    pub const SEEK_HEAD: u64 = 0x114D_9B74;
    pub const SEEK: u64 = 0x4DBB;
    pub const SEEK_ID: u64 = 0x53AB;
    pub const SEEK_POSITION: u64 = 0x53AC;
    pub const INFO: u64 = 0x1549_A966;
    pub const TIMESTAMP_SCALE: u64 = 0x2A_D7B1;
    pub const TRACKS: u64 = 0x1654_AE6B;
    pub const TRACK_ENTRY: u64 = 0xAE;
    pub const TRACK_NUMBER: u64 = 0xD7;
    pub const TRACK_TYPE: u64 = 0x83;
    pub const CODEC_ID: u64 = 0x86;
    pub const LANGUAGE: u64 = 0x22_B59C;
    pub const LANGUAGE_BCP47: u64 = 0x22_B59D;
    pub const NAME: u64 = 0x536E;
    pub const FORCED: u64 = 0x55AA;
    pub const HEARING_IMPAIRED: u64 = 0x55AB;
    pub const COMMENTARY: u64 = 0x55AF;
    pub const ENCODINGS: u64 = 0x6D80;
    pub const ENCODING: u64 = 0x6240;
    pub const ENCODING_TYPE: u64 = 0x5033;
    pub const COMPRESSION: u64 = 0x5034;
    pub const COMPRESSION_ALGORITHM: u64 = 0x4254;
    pub const COMPRESSION_BYTES: u64 = 0x4255;
    pub const CUES: u64 = 0x1C53_BB6B;
    pub const CUE_POINT: u64 = 0xBB;
    pub const CUE_TIME: u64 = 0xB3;
    pub const CUE_POSITIONS: u64 = 0xB7;
    pub const CUE_TRACK: u64 = 0xF7;
    pub const CUE_CLUSTER: u64 = 0xF1;
    pub const CUE_RELATIVE: u64 = 0xF0;
    pub const CUE_DURATION: u64 = 0xB2;
    pub const CLUSTER: u64 = 0x1F43_B675;
    pub const BLOCK_GROUP: u64 = 0xA0;
    pub const BLOCK: u64 = 0xA1;
    pub const SIMPLE_BLOCK: u64 = 0xA3;
    pub const BLOCK_DURATION: u64 = 0x9B;
}

/// The type of a subtitle track.
const SUBTITLE: u64 = 0x11;
/// The language of a track that states none (RFC 9559, section 5.1.4.1.19).
const DEFAULT_LANGUAGE: &str = "eng";
/// The two ways to compress a block that this can undo: zlib, and the removal of the first bytes that
/// every block has.
const ZLIB: u64 = 0;
const HEADER: u64 = 3;

/// The first read of a file. Most files have the head and the tracks in it.
const HEAD: i64 = 64 << 10;
/// The longest start of an element: 4 bytes of id and 8 of size.
const ELEMENT_HEADER: i64 = 12;
/// How many elements there can be before the first cluster.
const MOST_HEAD_ELEMENTS: usize = 64;
/// What one read takes at the place of a block. A line of dialogue fits in it.
const BLOCK_READ: i64 = 512;

pub fn is_matroska(magic: &[u8]) -> bool {
    Header::at(magic).is_some_and(|header| header.id == id::EBML)
}

/// The id of an element, its data where it is a part, and where the next one starts.
type Element<'h> = (u64, Option<Cow<'h, [u8]>>, i64);

pub struct Matroska<'a> {
    source: Source<'a>,
    /// Where the data of the segment starts.
    start: i64,
    /// The nanoseconds of a tick.
    scale: u64,
    /// What [`Track`] doesn't say, in the same order.
    tracks: Vec<Own>,
    /// The length of the header of the last cluster. A muxer writes the same one for every cluster.
    usual_header: AtomicI64,
}

/// A track as the reader needs it.
#[derive(Default)]
struct Own {
    number: u64,
    zlib: bool,
    /// The bytes that the muxer took off the front of every block.
    stripped: Vec<u8>,
    cues: Vec<Block>,
    /// Why there is no block that can be read.
    miss: Option<Miss>,
}

/// The elements of the head of the segment that the reader needs.
#[derive(Default)]
struct Parts<'h> {
    seek_head: Option<Cow<'h, [u8]>>,
    info: Option<Cow<'h, [u8]>>,
    tracks: Option<Cow<'h, [u8]>>,
    cues: Option<Cow<'h, [u8]>>,
}

impl<'h> Parts<'h> {
    fn of(&mut self, id: u64) -> Option<&mut Option<Cow<'h, [u8]>>> {
        match id {
            id::SEEK_HEAD => Some(&mut self.seek_head),
            id::INFO => Some(&mut self.info),
            id::TRACKS => Some(&mut self.tracks),
            id::CUES => Some(&mut self.cues),
            _ => None,
        }
    }
}

fn is_part(id: u64) -> bool {
    Parts::default().of(id).is_some()
}

impl<'a> Matroska<'a> {
    pub fn open(source: Source<'a>) -> Result<(Vec<Track>, Self), Error> {
        let head = source.up_to(0, HEAD)?;
        let segment = Header::at(&head).map(|ebml| source.offset(ebml.length as i64, ebml.size));
        let segment = segment
            .and_then(|at| usize::try_from(at).ok())
            .filter(|at| *at < head.len());
        let header = segment.and_then(|at| Some((at, Header::at(&head[at..])?)));
        let Some((at, header)) = header.filter(|(_, header)| header.id == id::SEGMENT) else {
            return Err(damaged("it has no segment").into());
        };
        let mut held = Self {
            source,
            start: (at + header.length) as i64,
            scale: 1_000_000,
            tracks: Vec::new(),
            usual_header: AtomicI64::new(0),
        };
        let parts = held.head(&head)?;
        for (id, data) in elements(parts.info.as_deref().unwrap_or_default()) {
            if id == id::TIMESTAMP_SCALE {
                held.scale = number(data);
            }
        }
        let mut tracks = Vec::new();
        for (id, data) in elements(parts.tracks.as_deref().unwrap_or_default()) {
            if id != id::TRACK_ENTRY {
                continue;
            }
            if let Some((track, own)) = text_track(data) {
                held.source.budget.take_track()?;
                tracks.push(Track {
                    at: held.tracks.len(),
                    ..track
                });
                held.tracks.push(own);
            }
        }
        held.take_cues(parts.cues.as_deref().unwrap_or_default());
        for (track, own) in tracks.iter_mut().zip(&held.tracks) {
            track.cues = own.cues.len();
            track.miss = own
                .miss
                .clone()
                .or(own.cues.is_empty().then_some(Miss::NoIndex));
        }
        Ok((tracks, held))
    }

    /// Reads the parts of the head. Some muxers write the Cues after the clusters. So this goes
    /// through the elements before the first cluster, and then to each place that the SeekHead
    /// names.
    fn head<'h>(&mut self, head: &'h [u8]) -> Result<Parts<'h>, Error> {
        let mut parts = Parts::default();
        let mut places = HashMap::new();
        let mut at = self.start;
        for _ in 0..MOST_HEAD_ELEMENTS {
            match self.take(head, at, &mut parts, &mut places) {
                Ok((id::CLUSTER, _)) => break,
                Ok((_, next)) => at = next,
                // The SeekHead can name what is after a damaged element, and after the end of a file
                // without a cluster.
                Err(Error::Miss(_)) => break,
                Err(error) => return Err(error),
            }
        }
        for id in [id::SEEK_HEAD, id::INFO, id::TRACKS, id::CUES] {
            let Some(place) = places.get(&id).copied() else {
                continue;
            };
            let taken = parts.of(id).is_some_and(|part| part.is_some());
            if id == id::SEEK_HEAD || !taken {
                self.take(head, place, &mut parts, &mut places)?;
            }
        }
        if parts.tracks.is_none() {
            return Err(damaged("it has no tracks").into());
        }
        Ok(parts)
    }

    /// Reads the element at a place, and keeps it where it is a part. It answers its id, and where
    /// the next element starts.
    fn take<'h>(
        &mut self,
        head: &'h [u8],
        at: i64,
        parts: &mut Parts<'h>,
        places: &mut HashMap<u64, i64>,
    ) -> Result<(u64, i64), Error> {
        let (id, data, next) = self.element(head, at)?;
        let Some(data) = data else {
            return Ok((id, next));
        };
        if id == id::SEEK_HEAD {
            self.seek_places(&data, places);
        }
        if let Some(part) = parts.of(id) {
            part.get_or_insert(data);
        }
        Ok((id, next))
    }

    /// Adds the place that a SeekHead names for each part.
    fn seek_places(&self, seek_head: &[u8], places: &mut HashMap<u64, i64>) {
        for (id, seek) in elements(seek_head) {
            if id != id::SEEK {
                continue;
            }
            let (mut target, mut position) = (0, 0);
            for (id, data) in elements(seek) {
                match id {
                    id::SEEK_ID => target = number(data),
                    id::SEEK_POSITION => position = number(data),
                    _ => {}
                }
            }
            if is_part(target) {
                places
                    .entry(target)
                    .or_insert(self.source.offset(self.start, position));
            }
        }
    }

    /// The element at an offset. The bytes are from the first read of the file, where that has them.
    fn element<'h>(&mut self, head: &'h [u8], at: i64) -> Result<Element<'h>, Error> {
        let opening = usize::try_from(at)
            .ok()
            .and_then(|at| head.get(at..at.checked_add(ELEMENT_HEADER as usize)?));
        let opening = match opening {
            Some(opening) => Cow::Borrowed(opening),
            None => Cow::Owned(self.source.up_to(at, ELEMENT_HEADER)?),
        };
        let Some(header) = Header::at(&opening) else {
            return Err(damaged(format!("no element at {at}")).into());
        };
        let begins = at + header.length as i64;
        let next = self.source.offset(begins, header.size);
        if !is_part(header.id) {
            return Ok((header.id, None, next));
        }
        self.source.budget.take_index(header.size)?;
        let held = usize::try_from(next)
            .ok()
            .and_then(|next| head.get(begins as usize..next));
        let data = match held {
            Some(held) => Cow::Borrowed(held),
            None => Cow::Owned(self.source.exactly(begins, header.size as i64)?),
        };
        Ok((header.id, Some(data), next))
    }

    /// Takes the cues of the text tracks out of the Cues, which also have those of the video.
    fn take_cues(&mut self, cues: &[u8]) {
        let by_number: HashMap<u64, usize> = self
            .tracks
            .iter()
            .enumerate()
            .map(|(at, own)| (own.number, at))
            .collect();
        for (id, point) in elements(cues) {
            if id != id::CUE_POINT {
                continue;
            }
            let mut time = 0;
            for (id, data) in elements(point) {
                match id {
                    id::CUE_TIME => time = number(data),
                    id::CUE_POSITIONS => self.take_position(&by_number, time, data),
                    _ => {}
                }
            }
        }
    }

    fn take_position(&mut self, by_number: &HashMap<u64, usize>, time: u64, position: &[u8]) {
        let (mut track, mut cluster, mut relative, mut duration) = (0, 0, None, 0);
        for (id, data) in elements(position) {
            match id {
                id::CUE_TRACK => track = number(data),
                id::CUE_CLUSTER => cluster = number(data),
                id::CUE_RELATIVE => relative = Some(number(data)),
                id::CUE_DURATION => duration = number(data),
                _ => {}
            }
        }
        let Some(own) = by_number
            .get(&track)
            .map(|at| &mut self.tracks[*at])
            .filter(|own| own.miss.is_none())
        else {
            return;
        };
        let taken = match relative {
            Some(relative) => self
                .source
                .budget
                .take_cues(own.cues.len(), 1)
                .map(|()| relative),
            None => Err(Miss::NoIndex),
        };
        let relative = match taken {
            Ok(relative) => relative,
            Err(miss) => {
                self.source.budget.return_cues(own.cues.len());
                own.cues = Vec::new();
                own.miss = Some(miss);
                return;
            }
        };
        own.cues.push(
            match (
                milliseconds(time, self.scale),
                milliseconds(duration, self.scale),
            ) {
                (Some(start), Some(length)) => Block {
                    base: self.source.offset(self.start, cluster),
                    at: self.source.offset(0, relative),
                    size: 0,
                    start,
                    end: start + length,
                },
                // A place outside of the file is a damaged block for the reader.
                _ => Block {
                    base: -1,
                    ..Block::default()
                },
            },
        );
    }

    pub fn blocks(&self, track: &Track) -> &[Block] {
        &self.tracks[track.at].cues
    }

    /// Reads a block. A cue has the place of the block after the header of its cluster, and not the
    /// length of that header. So this tries the length that the last cluster had, and reads the
    /// header of this cluster only where there is then no block of the track.
    pub fn read(&self, track: &Track, block: Block) -> Result<Payload, Error> {
        let own = &self.tracks[track.at];
        let usual = self.usual_header.load(Ordering::Relaxed);
        if usual > 0 {
            match self.block_at(own, block, usual) {
                Err(error) if error.is_damage() => {}
                read => return read,
            }
        }
        let opening = self.source.up_to(block.base, ELEMENT_HEADER)?;
        let Some(header) = Header::at(&opening).filter(|header| header.id == id::CLUSTER) else {
            return Err(damaged(format!("no cluster at {}", block.base)).into());
        };
        self.usual_header
            .store(header.length as i64, Ordering::Relaxed);
        self.block_at(own, block, header.length as i64)
    }

    fn block_at(&self, own: &Own, block: Block, header: i64) -> Result<Payload, Error> {
        if block.base < 0 || block.at < 0 {
            return Err(damaged("a cue outside the file").into());
        }
        let place = block.base + header + block.at;
        let mut data = self.source.up_to(place, BLOCK_READ)?;
        let found = Header::at(&data).filter(|found| {
            matches!(found.id, id::BLOCK_GROUP | id::SIMPLE_BLOCK) && found.size <= LARGEST_BLOCK
        });
        let Some(found) = found else {
            return Err(damaged(format!("no block at {place}")).into());
        };
        let size = found.size as usize;
        self.source.budget.take_payload(size)?;
        let whole = found.length + size;
        if whole > data.len() {
            data = self.source.exactly(place, whole as i64)?;
        }
        let data = &data[found.length..whole];
        let (mut frame, mut end) = (data, block.end);
        if found.id == id::BLOCK_GROUP {
            frame = &[];
            for (id, part) in elements(data) {
                match id {
                    id::BLOCK => frame = part,
                    id::BLOCK_DURATION => {
                        let ticks = number(part);
                        let length = milliseconds(ticks, self.scale);
                        end = block.start
                            + length.ok_or_else(|| damaged(format!("a block of {ticks} ticks")))?;
                    }
                    _ => {}
                }
            }
        }
        let data = own.decode(frame, &self.source.budget)?;
        Ok(Payload {
            start: block.start,
            end,
            data,
        })
    }
}

/// The bits of a block's flags that say that it has several frames.
const LACED: u8 = 0x06;

impl Own {
    /// The text of a block: what is after the number of its track, two bytes of time, and a byte of
    /// flags.
    fn decode(&self, data: &[u8], budget: &Budget) -> Result<Vec<u8>, Error> {
        let (owner, length) = variable(data, false).unwrap_or_default();
        if length == 0 || owner != self.number || data.len() < length + 3 {
            return Err(damaged(format!(
                "a block of track {owner}, and not of track {}",
                self.number
            ))
            .into());
        }
        if data[length + 2] & LACED != 0 {
            return Err(damaged("a subtitle block with several frames").into());
        }
        let data = &data[length + 3..];
        let mut text = self.stripped.clone();
        if self.zlib {
            let mut decoder = ZlibDecoder::new(data).take(LARGEST_BLOCK + 1);
            let size = decoder
                .read_to_end(&mut text)
                .map_err(|_| damaged("a block that can't be decompressed"))?;
            if size as u64 > LARGEST_BLOCK {
                return Err(damaged(format!("a block of more than {LARGEST_BLOCK} bytes")).into());
            }
        } else {
            text.extend_from_slice(data);
        }
        if self.zlib || !self.stripped.is_empty() {
            budget.take_payload(text.len())?;
        }
        Ok(text)
    }

    /// Reads how the muxer encoded the blocks, and says whether this can undo it. It can't undo
    /// encryption, and the two old algorithms.
    fn take_encodings(&mut self, encodings: &[u8]) -> bool {
        let mut count = 0;
        for (_, encoding) in elements(encodings).filter(|(id, _)| *id == id::ENCODING) {
            count += 1;
            for (id, data) in elements(encoding) {
                let can_undo = match id {
                    id::ENCODING_TYPE => number(data) == 0,
                    id::COMPRESSION => self.take_compression(data),
                    _ => true,
                };
                if !can_undo {
                    return false;
                }
            }
        }
        count <= 1
    }

    fn take_compression(&mut self, compression: &[u8]) -> bool {
        let (mut algorithm, mut stripped): (u64, &[u8]) = (ZLIB, &[]);
        for (id, data) in elements(compression) {
            match id {
                id::COMPRESSION_ALGORITHM => algorithm = number(data),
                id::COMPRESSION_BYTES => stripped = data,
                _ => {}
            }
        }
        match algorithm {
            ZLIB => self.zlib = true,
            HEADER if stripped.len() as u64 <= LARGEST_BLOCK => self.stripped = stripped.to_vec(),
            _ => return false,
        }
        true
    }
}

/// A track entry as a text subtitle track. None for any other track: video, sound, pictures of text,
/// and text that this can't decompress.
fn text_track(entry: &[u8]) -> Option<(Track, Own)> {
    let mut track = Track {
        language: DEFAULT_LANGUAGE.to_owned(),
        ..Track::default()
    };
    let mut own = Own::default();
    let (mut kind, mut codec, mut tag) = (0, String::new(), String::new());
    let mut is_readable = true;
    for (id, data) in elements(entry) {
        match id {
            id::TRACK_NUMBER => own.number = number(data),
            id::TRACK_TYPE => kind = number(data),
            id::CODEC_ID => codec = terminated(data),
            id::LANGUAGE => track.language = terminated(data),
            id::LANGUAGE_BCP47 => tag = terminated(data),
            id::NAME => track.name = terminated(data),
            id::FORCED => track.forced = number(data) == 1,
            id::HEARING_IMPAIRED => track.hearing_impaired = number(data) == 1,
            id::COMMENTARY => track.commentary = number(data) == 1,
            id::ENCODINGS => is_readable = own.take_encodings(data),
            _ => {}
        }
    }
    // A track with both has the older element for readers that don't know the newer one.
    if !tag.is_empty() {
        track.language = tag;
    }
    track.format = match codec.as_str() {
        "S_TEXT/UTF8" | "S_TEXT/ASCII" | "S_TEXT/WEBVTT" => Format::SubRip,
        "S_TEXT/ASS" | "S_TEXT/SSA" | "S_ASS" | "S_SSA" => Format::SubStation,
        _ => return None,
    };
    (is_readable && kind == SUBTITLE).then_some((track, own))
}
