//! The text subtitle tracks inside a video, without a read of the video. A Matroska file has a cue
//! for each block of a subtitle track, and an mp4 file has a table of every sample. So this reads the
//! index of the file, and then a few hundred bytes for each line of dialogue: about a megabyte for a
//! film.
//!
//! Every size and every offset in a file is only what the file says. Each one is checked against
//! the size of the file, and against a budget for all of the file ([`budget`]), before anything
//! allocates or reads. So a damaged file gives an error and never a large allocation.

mod budget;
mod ebml;
mod matroska;
mod mp4;
mod subrip;
mod text;

use std::fmt;
use std::io::{self, ErrorKind};
use std::os::unix::fs::FileExt;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Mutex, PoisonError};

use budget::{Budget, DAMAGED_SHARE, MOST_TEXT};
use matroska::Matroska;
use mp4::Mp4;
pub use subrip::sub_rip;
use text::Format;

/// Why a file or a track has no text here. A second read of the same file gives the same answer.
#[derive(Clone, Debug, PartialEq)]
pub enum Miss {
    /// Another container, or a damaged or truncated file. The text says what was wrong.
    Format(String),
    /// More than the budget of one file.
    Limit(String),
    /// A track whose blocks the index doesn't have. Only a read of the whole file could find them.
    NoIndex,
}

impl Miss {
    /// Whether only one block of a track is damaged, and not the rest.
    fn is_damage(&self) -> bool {
        matches!(self, Self::Format(_))
    }
}

impl fmt::Display for Miss {
    fn fmt(&self, text: &mut fmt::Formatter) -> fmt::Result {
        match self {
            Self::Format(why) | Self::Limit(why) => {
                text.write_str("not a readable Matroska or mp4 file")?;
                if why.is_empty() {
                    Ok(())
                } else {
                    write!(text, ": {why}")
                }
            }
            Self::NoIndex => text.write_str("the file has no index of the track"),
        }
    }
}

#[derive(Debug)]
pub enum Error {
    Miss(Miss),
    /// The read failed, so it says nothing about the file.
    Read(io::Error),
}

impl Error {
    fn is_damage(&self) -> bool {
        matches!(self, Self::Miss(miss) if miss.is_damage())
    }
}

impl From<Miss> for Error {
    fn from(miss: Miss) -> Self {
        Self::Miss(miss)
    }
}

impl fmt::Display for Error {
    fn fmt(&self, text: &mut fmt::Formatter) -> fmt::Result {
        match self {
            Self::Miss(miss) => miss.fmt(text),
            Self::Read(error) => error.fmt(text),
        }
    }
}

fn damaged(why: impl Into<String>) -> Miss {
    Miss::Format(why.into())
}

/// Something with the bytes of a video. A fact wraps the file, so that the end of the program and a
/// server that doesn't answer end its reads.
pub trait ReadAt: Sync {
    /// Reads some bytes at an offset, as `pread` does. 0 is the end of the file.
    fn read_at(&self, data: &mut [u8], offset: u64) -> io::Result<usize>;
}

impl ReadAt for std::fs::File {
    fn read_at(&self, data: &mut [u8], offset: u64) -> io::Result<usize> {
        FileExt::read_at(self, data, offset)
    }
}

/// A text subtitle track. The language and the name are as the file has them, and the language is
/// empty where it has none.
#[derive(Clone, Debug, Default)]
pub struct Track {
    pub language: String,
    pub name: String,
    pub forced: bool,
    pub hearing_impaired: bool,
    pub commentary: bool,
    /// How many blocks the index has for the track.
    pub cues: usize,
    /// Why there is no block that can be read. The other tracks are not affected.
    pub miss: Option<Miss>,
    format: Format,
    /// The place in the list of the container.
    at: usize,
}

/// A line of dialogue: its times in milliseconds from the start of the file, and its text.
#[derive(Clone, Debug, PartialEq)]
pub struct Cue {
    pub start: i64,
    pub end: i64,
    pub text: String,
}

/// An open video and its text subtitle tracks.
pub struct Video<'a> {
    pub tracks: Vec<Track>,
    container: Container<'a>,
}

enum Container<'a> {
    Matroska(Matroska<'a>),
    Mp4(Mp4<'a>),
}

/// The place of a block in the file, and the times that the index gives it. Each container says
/// what `base` is.
#[derive(Clone, Copy, Debug, Default)]
struct Block {
    base: i64,
    at: i64,
    size: i64,
    start: i64,
    end: i64,
}

/// The bytes of a block with its times.
struct Payload {
    start: i64,
    end: i64,
    data: Vec<u8>,
}

/// The first bytes of a file, which say what container it is.
const MAGIC: i64 = 12;

impl<'a> Video<'a> {
    /// Reads the head and the index of a video of this size.
    pub fn open(file: &'a dyn ReadAt, size: i64) -> Result<Self, Error> {
        let source = Source {
            file,
            size,
            budget: Budget::default(),
        };
        let magic = source.up_to(0, MAGIC)?;
        if matroska::is_matroska(&magic) {
            let (tracks, container) = Matroska::open(source)?;
            Ok(Self {
                tracks,
                container: Container::Matroska(container),
            })
        } else if mp4::is_mp4(&magic) {
            let (tracks, container) = Mp4::open(source)?;
            Ok(Self {
                tracks,
                container: Container::Mp4(container),
            })
        } else {
            Err(damaged("").into())
        }
    }

    /// Reads every line of a track, in the order of their times, with so many reads at once. A block
    /// without text gives no line.
    ///
    /// A few damaged blocks don't lose the rest of the track, so up to one in [`DAMAGED_SHARE`] is
    /// left out. A track with more isn't the text of the film.
    pub fn cues(&self, track: &Track, width: usize) -> Result<Vec<Cue>, Error> {
        if let Some(miss) = &track.miss {
            return Err(miss.clone().into());
        }
        let blocks = match &self.container {
            Container::Matroska(held) => held.blocks(track),
            Container::Mp4(held) => held.blocks(track),
        };
        let may_be_damaged = blocks.len().div_ceil(DAMAGED_SHARE);
        let (kept, damaged) = (AtomicUsize::new(0), AtomicUsize::new(0));
        let mut cues = each(blocks.len(), width, |at| {
            let read = match &self.container {
                Container::Matroska(held) => held.read(track, blocks[at]),
                Container::Mp4(held) => held.read(blocks[at]),
            };
            let held = match read {
                Err(error) if error.is_damage() => {
                    let damaged = damaged.fetch_add(1, Ordering::Relaxed) + 1;
                    return if damaged < blocks.len() && damaged <= may_be_damaged {
                        Ok(None)
                    } else {
                        Err(error)
                    };
                }
                read => read?,
            };
            let text = track.format.text(&held.data);
            if kept.fetch_add(text.len(), Ordering::Relaxed) + text.len() > MOST_TEXT {
                return Err(Miss::Limit(format!(
                    "a track with more than {MOST_TEXT} bytes of text"
                ))
                .into());
            }
            Ok((!text.is_empty()).then_some(Cue {
                start: held.start,
                end: held.end,
                text,
            }))
        })?;
        cues.sort_by_key(|cue| cue.start);
        Ok(cues)
    }
}

/// The stack of a thread that reads blocks.
const STACK: usize = 128 * 1024;

/// Runs `read` for every number under `count`, in so many threads, and answers what they gave in the
/// order of the numbers. The first error ends the rest.
fn each<T: Send>(
    count: usize,
    width: usize,
    read: impl Fn(usize) -> Result<Option<T>, Error> + Sync,
) -> Result<Vec<T>, Error> {
    let next = AtomicUsize::new(0);
    let failed = Mutex::new(None);
    let work = || {
        let mut held = Vec::new();
        loop {
            let at = next.fetch_add(1, Ordering::Relaxed);
            if at >= count {
                return held;
            }
            match read(at) {
                Ok(Some(one)) => held.push((at, one)),
                Ok(None) => {}
                Err(error) => {
                    next.store(count, Ordering::Relaxed);
                    failed
                        .lock()
                        .unwrap_or_else(PoisonError::into_inner)
                        .get_or_insert(error);
                    return held;
                }
            }
        }
    };
    let mut held = std::thread::scope(|scope| {
        // This thread reads too, so a system without room for another one still reads the track.
        let others: Vec<_> = (1..width.min(count))
            .filter_map(|_| {
                std::thread::Builder::new()
                    .stack_size(STACK)
                    .spawn_scoped(scope, work)
                    .ok()
            })
            .collect();
        let mut held = work();
        for other in others {
            held.extend(
                other
                    .join()
                    .unwrap_or_else(|panic| std::panic::resume_unwind(panic)),
            );
        }
        held
    });
    if let Some(error) = failed.into_inner().unwrap_or_else(PoisonError::into_inner) {
        return Err(error);
    }
    held.sort_unstable_by_key(|(at, _)| *at);
    Ok(held.into_iter().map(|(_, one)| one).collect())
}

/// The bytes of a file, with a check of every offset and every length.
struct Source<'a> {
    file: &'a dyn ReadAt,
    size: i64,
    budget: Budget,
}

impl Source<'_> {
    /// Reads exactly so many bytes at an offset. A range outside of the file is a miss.
    fn exactly(&self, offset: i64, length: i64) -> Result<Vec<u8>, Error> {
        let size = self.size;
        if offset < 0 || length < 0 || offset > size || length > size - offset {
            return Err(damaged(format!(
                "it names {length} bytes at {offset} of a file of {size} bytes"
            ))
            .into());
        }
        let mut data = vec![0; length as usize];
        let mut read = 0;
        while read < data.len() {
            let at = offset + read as i64;
            match self.file.read_at(&mut data[read..], at as u64) {
                Ok(0) => return Err(damaged(format!("it ended at {at} of {size} bytes")).into()),
                Ok(more) => read += more,
                Err(error) if error.kind() == ErrorKind::Interrupted => {}
                Err(error) => return Err(Error::Read(error)),
            }
        }
        Ok(data)
    }

    /// Reads so many bytes at an offset, or fewer where the file ends first.
    fn up_to(&self, offset: i64, length: i64) -> Result<Vec<u8>, Error> {
        if offset < 0 || offset > self.size {
            return self.exactly(offset, length);
        }
        self.exactly(offset, length.min(self.size - offset))
    }

    /// An offset from a base, both as the file states them. It is -1, which every read refuses, for
    /// one that can't be in the file.
    fn offset(&self, base: i64, add: u64) -> i64 {
        match i64::try_from(add) {
            Ok(add) if base >= 0 && add <= self.size => base.saturating_add(add),
            _ => -1,
        }
    }
}

/// A time past this many hours is damage.
const MOST_HOURS: u64 = 1000;

/// A time of so many ticks of so many nanoseconds, in milliseconds. None for a time that no video
/// has.
fn milliseconds(ticks: u64, nanoseconds: u64) -> Option<i64> {
    const LONGEST: u64 = MOST_HOURS * 3600 * 1_000_000_000;
    let most = LONGEST.checked_div(nanoseconds)?;
    (ticks <= most).then(|| (ticks * nanoseconds / 1_000_000) as i64)
}

#[cfg(test)]
mod tests;
