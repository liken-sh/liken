//! The pitch of one input: each note through its attack, drift and vibrato,
//! and the reading that a player follows.

use std::collections::VecDeque;

use super::KEPT;
use crate::contract;

/// How long one note has to hold before its input can have the tuner, in
/// seconds. It is what `control` takes for somebody who plays. A drum or a cough
/// doesn't hold that long.
const HOLDS: f64 = 0.5;

/// The detector can lose a note for a line or two, in seconds.
const DROPOUT: f64 = 0.15;

/// The start of a note slides, so it doesn't count in a mean, in seconds.
pub const ATTACK: f64 = 0.1;

/// The reading is the mean over this time, in seconds. It has two turns of a
/// vibrato, whose middle is the pitch that people hear.
const MEAN: f64 = 0.4;

/// How often the reading changes, in seconds. Nobody can read a number that
/// changes 20 times a second, and the trace shows each value.
const PACE: f64 = 0.25;

/// How long the reading stays after its note, in seconds.
const STAYS: f64 = 3.0;

/// About 50 cents off, a pitch is between two notes. The first of them goes
/// on a little longer, so that the page doesn't change back and forth.
const NEAREST: f64 = 52.0;

#[derive(Debug, Default)]
pub struct Pitch {
    pub notes: VecDeque<Note>,
    reading: Option<Reading>,
    read_at: f64,
    /// When a note had held for the first time.
    pub since: Option<f64>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Note {
    /// The MIDI number.
    pub key: u8,
    /// Seconds, and cents above the note.
    pub points: Vec<(f64, f64)>,
    pub end: Option<f64>,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Reading {
    pub key: u8,
    /// There is none in the attack of a note.
    pub cents: Option<f64>,
}

impl Note {
    pub fn start(&self) -> f64 {
        self.points[0].0
    }

    pub fn last(&self) -> f64 {
        self.points[self.points.len() - 1].0
    }

    /// The mean of the last moments before `at`, which a reading at that
    /// second shows. There is none in the attack.
    ///
    /// The weight of a value falls to both ends, because a plain mean of a
    /// vibrato moves with it unless it covers whole turns.
    pub fn mean(&self, at: f64) -> Option<f64> {
        let center = at - MEAN / 2.0;
        let weight = |t: f64| {
            let angle = (t - center) / (MEAN + 0.1) * std::f64::consts::PI;
            angle.cos().powi(2)
        };
        let points = self.between(at - MEAN, at)?.iter();
        let (sum, weights) = points.fold((0.0, 0.0), |(sum, weights), (t, cents)| {
            (sum + weight(*t) * cents, weights + weight(*t))
        });
        Some(sum / weights)
    }

    /// The middle of the pitch around `at`. At the end of the note it is the
    /// same as [`Note::mean`], so a line of it ends at the reading.
    pub fn middle(&self, at: f64) -> Option<f64> {
        let first = self.start() + ATTACK + MEAN;
        self.mean((at + MEAN / 2.0).max(first).min(self.last()))
    }

    /// The points of this time without the attack, when there are any.
    fn between(&self, from: f64, until: f64) -> Option<&[(f64, f64)]> {
        let from = from.max(self.start() + ATTACK) - 0.001;
        let index = |second: f64| self.points.partition_point(|(t, _)| *t < second);
        let points = self.points.get(index(from)..index(until + 0.001))?;
        (!points.is_empty()).then_some(points)
    }

    /// How far a note that is over was off, when it held long enough to hear
    /// that.
    pub fn result(&self) -> Option<f64> {
        if self.end? - self.start() < HOLDS {
            return None;
        }
        let points = self.between(f64::NEG_INFINITY, f64::INFINITY)?;
        let sum: f64 = points.iter().map(|(_, cents)| cents).sum();
        Some(sum / points.len() as f64)
    }
}

impl Pitch {
    pub(super) fn hear(&mut self, heard: Option<&contract::Pitch>, now: f64) {
        while self
            .notes
            .front()
            .is_some_and(|note| note.last() < now - KEPT)
        {
            self.notes.pop_front();
        }
        let Some(heard) = heard else {
            if let Some(note) = self.notes.back_mut() {
                note.end.get_or_insert(now);
            }
            return;
        };
        let above = |key: u8| (f64::from(heard.note) - f64::from(key)) * 100.0 + heard.cents;
        let goes_on = self.notes.back().is_some_and(|note| {
            note.end.is_none_or(|end| now - end < DROPOUT) && above(note.key).abs() <= NEAREST
        });
        if !goes_on {
            self.start(heard.note, now);
        }
        let note = self.notes.back_mut().expect("a note that sounds");
        note.end = None;
        note.points.push((now, above(note.key)));
        if now - note.start() >= HOLDS {
            self.since.get_or_insert(now);
        }
        if now - self.read_at >= PACE - 0.001 {
            self.read(now);
        }
    }

    fn start(&mut self, key: u8, now: f64) {
        if let Some(note) = self.notes.back_mut() {
            note.end.get_or_insert(now);
        }
        self.notes.push_back(Note {
            key,
            points: Vec::new(),
            end: None,
        });
        // A string that is plucked again keeps its number until there is a
        // new one.
        if self.reading.is_none_or(|old| old.key != key) {
            self.reading = Some(Reading { key, cents: None });
        }
        self.read_at = now;
    }

    fn read(&mut self, now: f64) {
        let (Some(note), Some(reading)) = (self.notes.back(), &mut self.reading) else {
            return;
        };
        let Some(cents) = note.mean(now) else {
            return;
        };
        reading.cents = Some(cents);
        self.read_at = now;
    }

    /// The stream had a hole. Nobody knows how the note went on.
    pub(super) fn disconnect(&mut self) {
        if let Some(note) = self.notes.back_mut() {
            note.end.get_or_insert(note.points[note.points.len() - 1].0);
        }
    }

    pub fn sounds(&self) -> bool {
        self.notes.back().is_some_and(|note| note.end.is_none())
    }

    /// When the pitch sounded last.
    pub fn last(&self) -> f64 {
        self.notes.back().map_or(f64::NEG_INFINITY, Note::last)
    }

    /// The last reading and for how long its note has been over.
    pub fn reading(&self, now: f64) -> Option<(Reading, f64)> {
        let quiet = match self.notes.back()?.end {
            Some(end) => now - end,
            None => 0.0,
        };
        self.reading
            .filter(|_| quiet < STAYS)
            .map(|reading| (reading, quiet))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Hears each value for this many lines at 20 Hz, from second 0. `None`
    /// is a line without a pitch.
    fn heard(values: &[(usize, Option<(u8, f64)>)]) -> (Pitch, f64) {
        let mut pitch = Pitch::default();
        let mut line = 0;
        for &(count, value) in values {
            for _ in 0..count {
                let value = value.map(|(note, cents)| contract::Pitch { note, cents });
                pitch.hear(value.as_ref(), f64::from(line) / 20.0);
                line += 1;
            }
        }
        (pitch, f64::from(line - 1) / 20.0)
    }

    fn reading(values: &[(usize, Option<(u8, f64)>)]) -> Reading {
        let (pitch, now) = heard(values);
        pitch.reading(now).expect("a reading").0
    }

    fn keys(pitch: &Pitch) -> Vec<u8> {
        pitch.notes.iter().map(|note| note.key).collect()
    }

    #[test]
    fn only_a_note_that_holds_earns_the_tuner() {
        let short: Vec<_> = (60..70).map(|key| (6, Some((key, 0.0)))).collect();
        assert_eq!(heard(&short).0.since, None);
        assert_eq!(heard(&[(10, Some((60, 0.0)))]).0.since, None);
        assert_eq!(heard(&[(11, Some((60, 0.0)))]).0.since, Some(0.5));
    }

    #[test]
    fn a_new_note_has_no_number_during_its_attack() {
        let start = [(20, Some((60, 0.0))), (2, Some((64, -35.0)))];
        let reads = reading(&start);
        assert_eq!((reads.key, reads.cents), (64, None));
        let reads = reading(&[start[0], start[1], (6, Some((64, 7.0)))]);
        assert_eq!((reads.key, reads.cents.map(f64::round)), (64, Some(7.0)));
    }

    #[test]
    fn a_string_that_is_plucked_again_keeps_its_number() {
        let reads = reading(&[(20, Some((45, -18.0))), (6, None), (2, Some((45, -5.0)))]);
        assert_eq!(reads.cents.map(f64::round), Some(-18.0));
    }

    #[test]
    fn a_vibrato_is_read_at_its_middle() {
        let turns: Vec<_> = (0..60)
            .map(|line| (line as f64 / 20.0 * 5.5 * std::f64::consts::TAU).sin())
            .map(|turn| (1, Some((72, 6.0 + 15.0 * turn))))
            .collect();
        let cents = reading(&turns).cents.unwrap();
        assert!((cents - 6.0).abs() < 1.0, "{cents}");
    }

    #[test]
    fn the_middle_of_a_vibrato_ends_at_the_reading() {
        let turns: Vec<_> = (0..40)
            .map(|line| (line as f64 / 20.0 * 5.5 * std::f64::consts::TAU).sin())
            .map(|turn| (1, Some((72, 15.0 * turn))))
            .collect();
        let (pitch, now) = heard(&turns);
        let note = &pitch.notes[0];
        assert_eq!(note.middle(now), note.mean(now));
        for (at, _) in &note.points {
            assert!(note.middle(*at).unwrap().abs() < 2.0, "{at}");
        }
    }

    #[test]
    fn a_pitch_between_two_notes_stays_with_the_first() {
        let between = [(5, Some((60, 49.0))), (1, Some((61, -49.0)))].repeat(4);
        assert_eq!(keys(&heard(&between).0), [60]);
        let past = [(5, Some((60, 49.0))), (5, Some((61, -45.0)))];
        assert_eq!(keys(&heard(&past).0), [60, 61]);
    }

    #[test]
    fn a_short_dropout_does_not_break_a_note() {
        let hole = |lines| {
            let note = Some((60, 0.0));
            keys(&heard(&[(20, note), (lines, None), (20, note)]).0).len()
        };
        assert_eq!((hole(2), hole(6)), (1, 2));
    }

    #[test]
    fn a_note_that_is_over_says_how_it_was() {
        let result = |lines| {
            let notes = [(2, Some((60, -30.0))), (lines, Some((60, 8.0))), (1, None)];
            heard(&notes).0.notes[0].result()
        };
        assert_eq!(result(5), None);
        assert_eq!(result(20), Some(8.0));
        assert_eq!(heard(&[(30, Some((60, 8.0)))]).0.notes[0].result(), None);
    }

    #[test]
    fn a_reading_stays_three_seconds_after_its_note() {
        let (pitch, now) = heard(&[(20, Some((60, 0.0))), (1, None)]);
        assert_eq!(pitch.reading(now).unwrap().1, 0.0);
        assert!(pitch.reading(now + 2.9).is_some());
        assert!(pitch.reading(now + 3.1).is_none());
        assert!(Pitch::default().reading(0.0).is_none());
    }

    #[test]
    fn a_hole_in_the_stream_ends_a_note_at_its_last_value() {
        let (mut pitch, now) = heard(&[(20, Some((60, 0.0)))]);
        pitch.disconnect();
        assert_eq!(pitch.notes[0].end, Some(now));
        let again = contract::Pitch {
            note: 60,
            cents: 0.0,
        };
        pitch.hear(Some(&again), now + 90.0);
        assert_eq!(pitch.notes.len(), 1, "the old note is gone");
        assert!(pitch.sounds());
    }
}
