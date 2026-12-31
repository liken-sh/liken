use crate::{
    File, HEADER_CHUNK, META_END_OF_TRACK, META_EVENT, META_TEMPO, META_TIME_SIGNATURE,
    MICROSECONDS_PER_MINUTE, TRACK_CHUNK,
};

impl File {
    /// Returns the file with one track.
    pub fn bytes(&self) -> Vec<u8> {
        let mut events: Vec<(i64, [u8; 3])> = Vec::with_capacity(2 * self.notes.len());
        for note in &self.notes {
            events.push((note.start, [0x90 | note.channel, note.key, note.velocity]));
            events.push((
                note.start + note.length.max(1),
                [0x80 | note.channel, note.key, 0],
            ));
        }
        // At one time, the end of a note comes before the start of the next. The
        // status of an end, 0x80, is the lower one.
        events.sort_by_key(|(at, message)| (*at, message[0] & 0xF0));

        let tempo = (MICROSECONDS_PER_MINUTE / self.quarter_notes_per_minute).round() as u32;
        let [_, high, middle, low] = tempo.to_be_bytes();
        let exponent = self.unit.trailing_zeros() as u8;
        let mut track = vec![0, META_EVENT, META_TEMPO, 3, high, middle, low];
        track.extend([
            0,
            META_EVENT,
            META_TIME_SIGNATURE,
            4,
            self.beats as u8,
            exponent,
            (96 / self.unit) as u8,
            8,
        ]);
        let mut now = 0;
        for (at, message) in events {
            append_number(&mut track, at - now);
            track.extend(message);
            now = at;
        }
        append_number(&mut track, (self.length - now).max(0));
        track.extend([META_EVENT, META_END_OF_TRACK, 0]);

        let mut file = [HEADER_CHUNK, &[0, 0, 0, 6, 0, 0, 0, 1]].concat();
        file.extend((self.ticks_per_quarter_note as u16).to_be_bytes());
        file.extend(TRACK_CHUNK);
        file.extend((track.len() as u32).to_be_bytes());
        file.extend(track);
        file
    }
}

/// Writes a number of variable length: seven bits in a byte, the highest first, with
/// the top bit set in all but the last.
fn append_number(to: &mut Vec<u8>, number: i64) {
    let sevens = (64 - number.leading_zeros()).div_ceil(7).max(1);
    for place in (0..sevens).rev() {
        let more = if place > 0 { 0x80 } else { 0 };
        to.push((number >> (7 * place) & 0x7F) as u8 | more);
    }
}
