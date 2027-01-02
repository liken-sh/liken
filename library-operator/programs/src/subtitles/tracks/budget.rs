//! What one file can take. A few bytes of a file can claim a gigabyte, or name one large block a
//! hundred thousand times. A limit for each element or each track isn't enough for that, because a
//! file has as many of them as it likes. So all the reads of a file share one budget.

use std::sync::atomic::{AtomicUsize, Ordering};

use super::Miss;

/// The bytes of the index, which are in memory together: the head and the Cues of Matroska, or the
/// moov box. The Cues of a film are under a megabyte, and the moov box of a film of three hours is
/// under 10 MB.
const MOST_INDEX: u64 = 16 << 20;
/// The blocks of all the text tracks, which are in memory while the file is open, and those of one
/// track. A film has one or two thousand in each language, and a track of typeset signs has tens of
/// thousands.
const MOST_FILE_CUES: usize = 150_000;
const MOST_CUES: usize = 60_000;
/// The text tracks. A disc with every language has under a hundred.
const MOST_TRACKS: usize = 256;
/// The bytes of the blocks, as they are in the file, and again after they are decompressed. This is
/// for a file whose cues all name one block.
const MOST_PAYLOAD: usize = 32 << 20;
/// The largest block, and the most text of a track. The text of a film is about 80 KB.
pub const LARGEST_BLOCK: u64 = 1 << 20;
pub const MOST_TEXT: usize = 4 << 20;
/// One in this many blocks of a track can be damaged, and the rest is still its text.
pub const DAMAGED_SHARE: usize = 20;

/// What the reads of a file took so far. One thread opens a file, and several read its blocks.
#[derive(Default)]
pub struct Budget {
    index: u64,
    tracks: usize,
    cues: usize,
    payload: AtomicUsize,
}

fn over(what: &str, most: impl std::fmt::Display, of: &str) -> Miss {
    Miss::Limit(format!("{what} more than {most} {of}"))
}

impl Budget {
    pub fn take_index(&mut self, bytes: u64) -> Result<(), Miss> {
        if bytes > MOST_INDEX - self.index {
            return Err(over("its index has", MOST_INDEX, "bytes"));
        }
        self.index += bytes;
        Ok(())
    }

    pub fn take_track(&mut self) -> Result<(), Miss> {
        self.tracks += 1;
        if self.tracks > MOST_TRACKS {
            return Err(over("it has", MOST_TRACKS, "text tracks"));
        }
        Ok(())
    }

    /// Takes more blocks for a track that has some.
    pub fn take_cues(&mut self, held: usize, more: usize) -> Result<(), Miss> {
        if more > MOST_CUES - held {
            return Err(over("a track with", MOST_CUES, "lines"));
        }
        if more > MOST_FILE_CUES - self.cues {
            return Err(over("its tracks have", MOST_FILE_CUES, "lines"));
        }
        self.cues += more;
        Ok(())
    }

    /// Gives back the blocks of a track that nothing will read.
    pub fn return_cues(&mut self, held: usize) {
        self.cues -= held;
    }

    pub fn take_payload(&self, bytes: usize) -> Result<(), Miss> {
        if self.payload.fetch_add(bytes, Ordering::Relaxed) + bytes > MOST_PAYLOAD {
            return Err(over("its blocks have", MOST_PAYLOAD, "bytes"));
        }
        Ok(())
    }
}
