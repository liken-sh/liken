//! Writes a standard MIDI file, format 1, in which one tick is one frame of
//! the audio.
//!
//! The tempo is constant, so the notes line up with the WAV files in a DAW
//! without a tempo map.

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
    bytes: Vec<u8>,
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

/// Writes a file of these tracks. Every track ends at the frame `end`, so the
/// file is as long as the audio. Returns `None` when the format can't have
/// the sample rate, or that much of a track.
pub fn file(name: &str, sample_rate: u32, end: u64, tracks: Vec<Track>) -> Option<Vec<u8>> {
    let (division, quarter) = division(sample_rate)?;
    let mut first = Track::new(name);
    first.meta(0, TEMPO, &quarter.to_be_bytes()[1..]);
    let count = u16::try_from(tracks.len() + 1).ok()?;
    let mut file = b"MThd\0\0\0\x06\0\x01".to_vec();
    file.extend(count.to_be_bytes());
    file.extend(division.to_be_bytes());
    for mut track in [first].into_iter().chain(tracks) {
        track.meta(end, END_OF_TRACK, &[]);
        file.extend(b"MTrk");
        file.extend(u32::try_from(track.bytes.len()).ok()?.to_be_bytes());
        file.extend(track.bytes);
    }
    Some(file)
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
        let file = file("synth", 48_000, 328, vec![track]).unwrap();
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
