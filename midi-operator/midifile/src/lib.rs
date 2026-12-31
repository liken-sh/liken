//! Reads and writes Standard MIDI Files. A [`File`] is one pattern: one tempo at its
//! start, and one meter. A [`Song`] is what any other file has.

mod read;
mod write;

/// One pattern. Its times are in ticks of the file.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct File {
    pub ticks_per_quarter_note: i64,
    pub quarter_notes_per_minute: f64,
    pub beats: i64,
    pub unit: i64,
    /// Where the file ends, which can be after its last note.
    pub length: i64,
    /// In the order of their start.
    pub notes: Vec<Note>,
}

/// One note, from its start to its end.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Note {
    pub start: i64,
    pub length: i64,
    pub channel: u8,
    pub key: u8,
    pub velocity: u8,
    /// Only in a [`Song`]. The file never ends the note, so it goes on to the end of
    /// its track.
    pub open: bool,
}

/// A file with its changes of tempo and meter. Its times are in ticks of the file,
/// and each list is in the order of time.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Song {
    pub ticks_per_quarter_note: i64,
    /// Where the file ends, which can be after its last note.
    pub length: i64,
    pub notes: Vec<Note>,
    pub tempos: Vec<Tempo>,
    pub meters: Vec<Meter>,
    pub pedals: Vec<Pedal>,
}

/// Counts from a time until the next one.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Tempo {
    pub at: i64,
    pub quarter_notes_per_minute: f64,
}

/// Counts from a time until the next one. The beats can be 0 in a broken file.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Meter {
    pub at: i64,
    pub beats: i64,
    pub unit: i64,
}

/// A move of the sustain pedal of a channel.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Pedal {
    pub at: i64,
    pub channel: u8,
    pub down: bool,
}

impl File {
    /// The length of one bar, in ticks.
    pub fn bar_length(&self) -> i64 {
        self.ticks_per_quarter_note * 4 * self.beats / self.unit
    }

    /// How many bars the pattern has. A program can put the end of its last note, and
    /// so the end of the file, a little after the last bar. So the end counts only
    /// when it's exactly at the end of a bar.
    pub fn bars(&self) -> i64 {
        let bar = self.bar_length();
        let whole = if self.length % bar == 0 {
            self.length / bar
        } else {
            0
        };
        self.notes
            .iter()
            .map(|note| note.start / bar + 1)
            .fold(whole, i64::max)
    }
}

const HEADER_CHUNK: &[u8] = b"MThd";
const TRACK_CHUNK: &[u8] = b"MTrk";

const META_EVENT: u8 = 0xFF;
const META_END_OF_TRACK: u8 = 0x2F;
const META_TEMPO: u8 = 0x51;
const META_TIME_SIGNATURE: u8 = 0x58;

const SUSTAIN_PEDAL: u8 = 64;

const MICROSECONDS_PER_MINUTE: f64 = 60_000_000.0;
