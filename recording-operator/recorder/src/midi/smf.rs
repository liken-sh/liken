//! Writes a standard MIDI file, format 1, in which one tick is one frame of
//! the audio.
//!
//! The tempo is constant, so the notes line up with the WAV files in a DAW
//! without a tempo map. [`notes`] reads the notes of such a file.

use crate::midi::{Action, action};

/// The longest time between two events, in ticks. The format has at most 4
/// groups of 7 bits for it. At 48 kHz that's 93 minutes.
const MOST_DELTA: u64 = 0x0FFF_FFFF;

/// The highest number of ticks in a quarter note. The top bit of the field
/// means another unit.
const MOST_DIVISION: u64 = 0x7FFF;

/// The lengths of a quarter note to choose from, in microseconds: 120, 60,
/// 240, 480, and 960 beats per minute.
const QUARTERS: [u32; 5] = [500_000, 1_000_000, 250_000, 125_000, 62_500];

const TEXT: u8 = 0x01;
const TRACK_NAME: u8 = 0x03;
const INSTRUMENT_NAME: u8 = 0x04;
const END_OF_TRACK: u8 = 0x2F;
const TEMPO: u8 = 0x51;

/// Returns the ticks in a quarter note, and the microseconds that it takes,
/// so that a second has exactly `sample_rate` ticks. Returns `None` for a
/// rate that no sound card has.
fn division(sample_rate: u32) -> Option<(u16, u32)> {
    QUARTERS.into_iter().find_map(|quarter| {
        let ticks = u64::from(sample_rate) * u64::from(quarter);
        let division = ticks / 1_000_000;
        (ticks % 1_000_000 == 0 && (1..=MOST_DIVISION).contains(&division))
            .then_some((division as u16, quarter))
    })
}

/// The events of one track.
#[derive(Debug, Default)]
pub struct Track {
    /// The caller can take these at any time, and the next event still
    /// follows the last one.
    pub bytes: Vec<u8>,
    /// The frame of the last event.
    at: u64,
}

impl Track {
    pub fn new(name: &str) -> Self {
        let mut track = Self::default();
        track.meta(0, TRACK_NAME, name.as_bytes());
        track
    }

    /// Notes which patch plays the track.
    pub fn instrument(&mut self, patch: &str) {
        self.meta(self.at, INSTRUMENT_NAME, patch.as_bytes());
    }

    /// Adds a MIDI message, with its status byte. A message that began
    /// before the last one goes to the frame of that one.
    pub fn message(&mut self, frame: u64, message: &[u8]) {
        let Some((status, data)) = message.split_first() else {
            return;
        };
        self.wait_until(frame);
        match status {
            0x80..0xF0 => self.bytes.extend(message),
            0xF0 => self.block(0xF0, data),
            // The format has no other place for these messages, and 0xFF
            // begins a meta event.
            _ => self.block(0xF7, message),
        }
    }

    /// Ends the track at a frame, after its last event. When each one ends
    /// with the audio, the file is as long as that.
    pub fn end(&mut self, frame: u64) {
        self.meta(frame, END_OF_TRACK, &[]);
    }

    fn wait_until(&mut self, frame: u64) {
        let mut delta = frame.saturating_sub(self.at);
        while delta > MOST_DELTA {
            self.length(MOST_DELTA);
            self.bytes.extend([0xFF, TEXT, 0]);
            delta -= MOST_DELTA;
        }
        self.length(delta);
        self.at = self.at.max(frame);
    }

    fn meta(&mut self, frame: u64, kind: u8, data: &[u8]) {
        self.wait_until(frame);
        self.bytes.push(0xFF);
        self.block(kind, data);
    }

    fn block(&mut self, kind: u8, data: &[u8]) {
        self.bytes.push(kind);
        self.length(data.len() as u64);
        self.bytes.extend(data);
    }

    /// Adds a number in groups of 7 bits, the highest first.
    fn length(&mut self, number: u64) {
        for shift in [21, 14, 7] {
            if number >> shift > 0 {
                self.bytes.push((number >> shift) as u8 & 0x7F | 0x80);
            }
        }
        self.bytes.push(number as u8 & 0x7F);
    }
}

/// Returns what comes before the first of these tracks in the file: the
/// header, and a track with the name and the tempo. `lengths` has the bytes
/// of each track. Returns `None` when the format can't have the sample rate,
/// or that much of a track.
pub fn header(name: &str, sample_rate: u32, end: u64, lengths: &[u64]) -> Option<Vec<u8>> {
    let (division, quarter) = division(sample_rate)?;
    let mut first = Track::new(name);
    first.meta(0, TEMPO, &quarter.to_be_bytes()[1..]);
    first.end(end);
    let count = u16::try_from(lengths.len() + 1).ok()?;
    if lengths.iter().any(|length| u32::try_from(*length).is_err()) {
        return None;
    }
    let mut header = b"MThd\0\0\0\x06\0\x01".to_vec();
    header.extend(count.to_be_bytes());
    header.extend(division.to_be_bytes());
    header.extend(track_header(first.bytes.len() as u64));
    header.extend(first.bytes);
    Some(header)
}

/// Returns what comes before the bytes of a track.
pub fn track_header(length: u64) -> [u8; 8] {
    let mut header = *b"MTrk\0\0\0\0";
    header[4..].copy_from_slice(&(length as u32).to_be_bytes());
    header
}

/// Returns the frames at which the notes of a file begin, in no order. Returns
/// `None` for a file that isn't from here, or that another program saved, because
/// its ticks can be something else.
pub fn notes(file: &[u8], sample_rate: u32) -> Option<Vec<u64>> {
    let mut rest = file.strip_prefix(b"MThd\0\0\0\x06\0\x01")?;
    let _count = rest.split_off(..2)?;
    if *rest.split_off(..2)? != division(sample_rate)?.0.to_be_bytes() {
        return None;
    }
    let mut frames = Vec::new();
    while !rest.is_empty() {
        rest = rest.strip_prefix(b"MTrk")?;
        let length = u32::from_be_bytes(*rest.split_off(..4)?.as_array()?);
        let mut track = rest.split_off(..length as usize)?;
        let mut frame = 0;
        while !track.is_empty() {
            frame += number(&mut track)?;
            match *track.first()? {
                status @ 0x80..0xF0 => {
                    let length = if matches!(status, 0xC0..0xE0) { 2 } else { 3 };
                    let message = track.split_off(..length)?;
                    if let Some((_, Action::NoteOn { .. })) = action(message) {
                        frames.push(frame);
                    }
                }
                status @ (0xF0 | 0xF7 | 0xFF) => {
                    // A meta event has its kind before the length.
                    track.split_off(..if status == 0xFF { 2 } else { 1 })?;
                    let length = number(&mut track)?;
                    track.split_off(..length as usize)?;
                }
                _ => return None,
            }
        }
    }
    Some(frames)
}

/// Reads what [`Track::length`] wrote.
fn number(bytes: &mut &[u8]) -> Option<u64> {
    let mut number = 0;
    for _ in 0..4 {
        let byte = *bytes.split_off_first()?;
        number = number << 7 | u64::from(byte & 0x7F);
        if byte < 0x80 {
            return Some(number);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_second_has_as_many_ticks_as_frames_at_every_common_rate() {
        for (rate, want) in [
            (44_100, Some((22_050, 500_000))),
            (48_000, Some((24_000, 500_000))),
            (88_200, Some((22_050, 250_000))),
            (96_000, Some((24_000, 250_000))),
            (176_400, Some((22_050, 125_000))),
            (192_000, Some((24_000, 125_000))),
            (11_025, Some((11_025, 1_000_000))),
            (44_101, None),
            (0, None),
        ] {
            assert_eq!(division(rate), want, "at {rate} Hz");
        }
    }

    #[test]
    fn a_file_has_a_header_the_tempo_and_each_track() {
        let mut track = Track::new("keys");
        track.message(200, &[0x90, 60, 100]);
        // A start inside a SysEx comes first.
        track.message(150, &[0xF0, 1, 0xF7]);
        track.message(200, &[0xFA]);
        track.instrument("Piano");
        track.end(328);
        let length = track.bytes.len() as u64;
        let header = header("synth", 48_000, 328, &[length]).unwrap();
        let file = [&header, &track_header(length)[..], &track.bytes].concat();
        let want = [
            &b"MThd\0\0\0\x06\0\x01\0\x02\x5D\xC0"[..],
            b"MTrk\0\0\0\x15",
            b"\0\xFF\x03\x05synth\0\xFF\x51\x03\x07\xA1\x20\x82\x48\xFF\x2F\0",
            b"MTrk\0\0\0\x24",
            b"\0\xFF\x03\x04keys\x81\x48\x90\x3C\x64\0\xF0\x02\x01\xF7\0\xF7\x01\xFA",
            b"\0\xFF\x04\x05Piano\x81\0\xFF\x2F\0",
        ]
        .concat();
        assert_eq!(file, want);

        assert_eq!(notes(&file, 48_000), Some(vec![200]));
        assert_eq!(notes(&file, 44_100), None, "another rate");
        for length in 0..file.len() {
            // A whole track before the cut is no fault.
            let found = notes(&file[..length], 48_000);
            assert!(found.is_none_or(|found| found.is_empty()), "{length} bytes");
        }
    }

    #[test]
    fn a_track_that_the_format_cannot_hold_is_refused() {
        let most = u64::from(u32::MAX);
        assert!(header("synth", 48_000, 0, &[most]).is_some());
        assert!(header("synth", 48_000, 0, &[most + 1]).is_none());
        assert!(header("synth", 44_101, 0, &[]).is_none());
    }

    #[test]
    fn a_long_pause_is_split_by_empty_texts() {
        let mut track = Track::default();
        track.message(2 * MOST_DELTA + 5, &[0xC0, 1]);
        assert_eq!(
            track.bytes,
            b"\xFF\xFF\xFF\x7F\xFF\x01\0\xFF\xFF\xFF\x7F\xFF\x01\0\x05\xC0\x01"
        );
        assert_eq!(track.at, 2 * MOST_DELTA + 5);
    }
}
