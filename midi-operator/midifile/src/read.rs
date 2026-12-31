use std::collections::HashMap;

use crate::{
    File, HEADER_CHUNK, META_END_OF_TRACK, META_EVENT, META_TEMPO, META_TIME_SIGNATURE,
    MICROSECONDS_PER_MINUTE, Meter, Note, Pedal, SUSTAIN_PEDAL, Song, TRACK_CHUNK, Tempo,
};

const SHORT: &str = "the file is cut off in the middle, export or copy it again";

impl File {
    /// Reads a file that is one pattern. Its tempo is the one at the start, and it has
    /// one meter.
    pub fn read(data: &[u8]) -> Result<Self, String> {
        let song = Song::read(data)?;
        let mut file = Self {
            ticks_per_quarter_note: song.ticks_per_quarter_note,
            quarter_notes_per_minute: 120.0,
            beats: 4,
            unit: 4,
            length: song.length,
            notes: song.notes,
        };
        file.notes.iter_mut().for_each(|note| note.open = false);
        if let Some(tempo) = song.tempos.iter().rfind(|tempo| tempo.at == 0) {
            file.quarter_notes_per_minute = tempo.quarter_notes_per_minute;
        }
        if let Some(first) = song.meters.first() {
            if song
                .meters
                .iter()
                .any(|meter| (meter.beats, meter.unit) != (first.beats, first.unit))
            {
                return Err("the file changes its meter, want one meter".into());
            }
            (file.beats, file.unit) = (first.beats, first.unit);
        }
        // A bar that isn't a whole number of ticks can't be counted.
        let (beats, unit, ticks) = (file.beats, file.unit, file.ticks_per_quarter_note);
        if beats == 0 || ticks * 4 * beats % unit != 0 || file.bar_length() == 0 {
            return Err(format!(
                "the file has the meter {beats}/{unit}, which its {ticks} ticks in a quarter note can't count"
            ));
        }
        Ok(file)
    }
}

impl Song {
    /// Reads a file of format 0 or 1, and joins its tracks. The file can be anybody's:
    /// reading takes time and memory in proportion to its size.
    pub fn read(data: &[u8]) -> Result<Self, String> {
        let (header, mut rest) = match chunk(data) {
            Ok((HEADER_CHUNK, header, rest)) if header.len() >= 6 => (header, rest),
            _ => return Err("this isn't a Standard MIDI File".into()),
        };
        let number = |at: usize| u16::from_be_bytes([header[at], header[at + 1]]);
        if number(0) > 1 {
            return Err(format!("the file has format {}, want 0 or 1", number(0)));
        }
        let division = number(4);
        if division == 0 || division >= 0x8000 {
            return Err("the file counts its time in seconds, want ticks in a quarter note".into());
        }
        let mut song = Self {
            ticks_per_quarter_note: division.into(),
            ..Self::default()
        };
        let mut missing = i64::from(number(2));
        while !rest.is_empty() {
            let (kind, body, after) = match chunk(rest) {
                Ok(found) => found,
                Err(_) if missing <= 0 => break, // Some programs leave a few bytes behind the last track.
                Err(error) => return Err(error),
            };
            rest = after;
            // The standard says to skip a chunk that we don't know.
            if kind == TRACK_CHUNK {
                missing -= 1;
                Track {
                    song: &mut song,
                    data: body,
                    at: 0,
                    status: 0,
                    sounding: HashMap::new(),
                }
                .read()?;
            }
        }
        song.notes.sort_by_key(|note| note.start);
        song.tempos.sort_by_key(|tempo| tempo.at);
        song.meters.sort_by_key(|meter| meter.at);
        song.pedals.sort_by_key(|pedal| pedal.at);
        Ok(song)
    }
}

/// The kind of a chunk, what is in it, and what comes after it.
type Chunk<'a> = (&'a [u8], &'a [u8], &'a [u8]);

fn chunk(data: &[u8]) -> Result<Chunk<'_>, String> {
    let (kind, rest) = data.split_at_checked(4).ok_or(SHORT)?;
    let (length, rest) = rest.split_first_chunk().ok_or(SHORT)?;
    let (body, rest) = rest
        .split_at_checked(u32::from_be_bytes(*length) as usize)
        .ok_or(SHORT)?;
    Ok((kind, body, rest))
}

struct Track<'a> {
    song: &'a mut Song,
    data: &'a [u8],
    at: i64,
    status: u8,
    /// The index of each note that hasn't ended, by channel and key.
    sounding: HashMap<(u8, u8), usize>,
}

impl<'a> Track<'a> {
    fn read(mut self) -> Result<(), String> {
        while !self.data.is_empty() {
            self.at += self.number()? as i64;
            if self.event()? {
                break;
            }
        }
        self.song.length = self.song.length.max(self.at);
        for &index in self.sounding.values() {
            let note = &mut self.song.notes[index];
            note.length = self.at - note.start;
            note.open = true;
        }
        Ok(())
    }

    /// Reads one event, and returns whether the track ended.
    fn event(&mut self) -> Result<bool, String> {
        // Without a status byte, the one of the last channel message counts.
        let mut status = self.status;
        if *self.data.first().ok_or(SHORT)? >= 0x80 {
            status = self.take(1)?[0];
        }
        match status {
            META_EVENT => self.meta(),
            0xF0 | 0xF7 => {
                let length = self.number()?;
                self.take(length)?;
                Ok(false)
            }
            0x80..=0xEF => {
                self.status = status;
                self.channel_message()?;
                Ok(false)
            }
            _ => Err("the file has something else where an event should begin".into()),
        }
    }

    fn meta(&mut self) -> Result<bool, String> {
        let kind = self.take(1)?[0];
        let length = self.number()?;
        match (kind, self.take(length)?) {
            (META_END_OF_TRACK, _) => return Ok(true),
            (META_TEMPO, &[high, middle, low]) => {
                let tempo = u32::from_be_bytes([0, high, middle, low]);
                if tempo > 0 {
                    let quarter_notes_per_minute = MICROSECONDS_PER_MINUTE / f64::from(tempo);
                    self.song.tempos.push(Tempo {
                        at: self.at,
                        quarter_notes_per_minute,
                    });
                }
            }
            (META_TIME_SIGNATURE, &[beats, exponent, ..]) => {
                if exponent > 6 {
                    return Err(format!(
                        "the file has a meter with the unit 2^{exponent}, want 64 or less"
                    ));
                }
                self.song.meters.push(Meter {
                    at: self.at,
                    beats: beats.into(),
                    unit: 1 << exponent,
                });
            }
            _ => {}
        }
        Ok(false)
    }

    fn channel_message(&mut self) -> Result<(), String> {
        let (kind, channel) = (self.status & 0xF0, self.status & 0x0F);
        let body = self.take(if kind == 0xC0 || kind == 0xD0 { 1 } else { 2 })?;
        if body.iter().any(|&byte| byte >= 0x80) {
            return Err(
                "the file has a byte over 127 in a note or a controller, export or copy it again"
                    .into(),
            );
        }
        if kind == 0xB0 && body[0] == SUSTAIN_PEDAL {
            self.song.pedals.push(Pedal {
                at: self.at,
                channel,
                down: body[1] >= 64,
            });
        }
        if kind != 0x80 && kind != 0x90 {
            return Ok(());
        }
        let (key, velocity) = (body[0], body[1]);
        if let Some(index) = self.sounding.remove(&(channel, key)) {
            let note = &mut self.song.notes[index];
            note.length = self.at - note.start;
        }
        // A start with velocity 0 is an end.
        if kind == 0x90 && velocity > 0 {
            self.sounding.insert((channel, key), self.song.notes.len());
            self.song.notes.push(Note {
                start: self.at,
                channel,
                key,
                velocity,
                ..Note::default()
            });
        }
        Ok(())
    }

    fn take(&mut self, length: usize) -> Result<&'a [u8], String> {
        let (taken, rest) = self.data.split_at_checked(length).ok_or(SHORT)?;
        self.data = rest;
        Ok(taken)
    }

    /// Reads a number of variable length, of 4 bytes at most.
    fn number(&mut self) -> Result<usize, String> {
        let mut number = 0;
        for _ in 0..4 {
            let byte = self.take(1)?[0];
            number = number << 7 | usize::from(byte & 0x7F);
            if byte < 0x80 {
                return Ok(number);
            }
        }
        Err("the file has a number of more than 4 bytes".into())
    }
}
