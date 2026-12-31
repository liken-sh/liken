//! The pitch of one input: its notes, and the reading that a player follows.
//!
//! `control` names the nearest note of each instant. A singer's vibrato can
//! pass the middle between two notes many times a second, so this follows the
//! sound and finds the notes by itself.

use std::collections::VecDeque;

use super::{
    KEPT,
    note::{MEAN, Note, mean},
    tuned::Tuned,
};

/// The detector can lose a note for a line or two, in seconds.
pub const DROPOUT: f64 = 0.15;

/// How often the reading changes, in seconds. Nobody can read a number that
/// changes 20 times a second, and the trace shows each value.
const PACE: f64 = 0.25;

/// How long the reading stays after its note, in seconds.
const STAYS: f64 = 3.0;

/// The middle of the sound can be this many cents off before it is the next
/// note. About 50 cents off it is between two notes, and the first of them
/// goes on a little longer.
const NEAREST: f64 = 60.0;

/// Two values in a row that are this many cents from the ones before are a
/// new note. No vibrato is that wide.
const LEAP: f64 = 120.0;

/// Three values in a row are a new note when they are this many cents from
/// the ones before...
const STEP: f64 = 50.0;

/// ...and this close together. A vibrato that is wide enough for a step
/// doesn't rest for a tenth of a second.
const RESTS: f64 = 20.0;

#[derive(Debug, Default)]
pub struct Pitch {
    pub notes: VecDeque<Note>,
    /// The last moments in cents above the MIDI note 0, across the notes.
    recent: Vec<(f64, f64)>,
    reading: Option<Reading>,
    read_at: f64,
    /// Somebody plays: a note held, and no long silence came after it.
    pub played: bool,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Reading {
    pub key: u8,
    /// There is none in the attack of a note.
    pub cents: Option<f64>,
    /// When this note began, or the first of several notes of one key in a
    /// row. The color of the letter comes from then on.
    pub since: f64,
    /// Whether the note is in tune. A note that is has no number on the page.
    pub tuned: Option<Tuned>,
}

impl Reading {
    /// The first reading of a note, in its attack.
    fn new(key: u8, since: f64) -> Self {
        Self {
            key,
            since,
            cents: None,
            tuned: None,
        }
    }
}

fn average(values: &[(f64, f64)]) -> f64 {
    values.iter().map(|(_, cents)| cents).sum::<f64>() / values.len() as f64
}

fn nearest(cents: f64) -> u8 {
    (cents / 100.0).round().clamp(0.0, 127.0) as u8
}

impl Pitch {
    /// Hears a pitch in cents above the MIDI note 0, or none.
    pub(super) fn hear(&mut self, heard: Option<f64>, now: f64) {
        let old = |note: &Note| note.last() < now - KEPT;
        while self.notes.front().is_some_and(old) {
            self.notes.pop_front();
        }
        let Some(cents) = heard else {
            if let Some(note) = self.notes.back_mut() {
                note.end.get_or_insert(now);
            }
            return;
        };
        let quiet = self.quiet(now);
        if quiet.is_none_or(|quiet| quiet >= STAYS) {
            self.played = false;
            self.reading = None;
        }
        if quiet.is_none_or(|quiet| quiet >= DROPOUT) {
            self.recent.clear();
            self.begin(nearest(cents), &[(now, cents)]);
        } else if let Some(note) = self.notes.back_mut() {
            note.push(now, cents - f64::from(note.key) * 100.0);
        }
        self.recent.retain(|(at, _)| *at >= now - MEAN - 0.101);
        self.recent.push((now, cents));
        self.follow(now);
        self.played |= self.notes.back().is_some_and(Note::holds);
        if now - self.read_at >= PACE - 0.001 || self.turned(now) {
            self.read(now);
        }
    }

    /// Whether the words of the reading are wrong by now. The color of the
    /// letter changes with every value, and the two may never disagree.
    fn turned(&self, now: f64) -> bool {
        let mean = self.notes.back().and_then(|note| note.mean(now));
        let tuned = self.reading.and_then(|reading| reading.tuned);
        mean.zip(tuned)
            .is_some_and(|(cents, tuned)| Tuned::of(cents, Some(tuned)) != tuned)
    }

    /// Finds out whether the sound has gone on to another note.
    fn follow(&mut self, now: f64) {
        let Some(note) = self.notes.back() else {
            return;
        };
        let key = f64::from(note.key) * 100.0;
        if let Some(count) = self.jump(key) {
            self.recent.drain(..self.recent.len() - count);
            return self.go_on(count, nearest(average(&self.recent)));
        }
        let middle = mean(&self.recent, now).unwrap_or(key);
        if (middle - key).abs() <= NEAREST {
            return;
        }
        // The first moments can't tell a vibrato from its middle.
        if now - note.start() < MEAN {
            self.rename(nearest(middle));
        } else {
            self.go_on(1, nearest(middle));
        }
    }

    /// How many of the last values are a new note after a leap or a step.
    fn jump(&self, key: f64) -> Option<usize> {
        let split = |count: usize| {
            let at = self.recent.len().checked_sub(count).filter(|at| *at > 0)?;
            let (before, new) = self.recent.split_at(at);
            Some((average(before), new))
        };
        let leaps = split(2).is_some_and(|(before, new)| {
            new.iter().all(|(_, cents)| cents - before > LEAP)
                || new.iter().all(|(_, cents)| before - cents > LEAP)
        });
        if leaps {
            return Some(2);
        }
        let steps = split(3).is_some_and(|(before, new)| {
            let middle = average(new);
            let rests = |(_, cents): &(f64, f64)| (cents - middle).abs() < RESTS / 2.0;
            (middle - before).abs() > STEP && (middle - key).abs() > STEP && new.iter().all(rests)
        });
        steps.then_some(3)
    }

    /// Ends the note before its last values and starts the next one there.
    fn go_on(&mut self, count: usize, key: u8) {
        let Some(note) = self.notes.back_mut() else {
            return;
        };
        if note.points.len() <= count || note.key == key {
            return self.rename(key);
        }
        let above = f64::from(note.key) * 100.0;
        let cut = note.cut(count);
        let points: Vec<_> = cut.iter().map(|(at, cents)| (*at, cents + above)).collect();
        self.begin(key, &points);
    }

    fn rename(&mut self, key: u8) {
        if let Some(note) = self.notes.back_mut().filter(|note| note.key != key) {
            note.rename(key);
            self.reading = Some(Reading::new(key, note.start()));
        }
    }

    fn begin(&mut self, key: u8, points: &[(f64, f64)]) {
        let above = f64::from(key) * 100.0;
        let [(start, cents), rest @ ..] = points else {
            return;
        };
        let mut note = Note::new(key, *start, cents - above);
        for (at, cents) in rest {
            note.push(*at, cents - above);
        }
        self.read_at = *start;
        self.notes.push_back(note);
        // A string that is plucked again keeps its number until there is a
        // new one.
        if self.reading.is_none_or(|old| old.key != key) {
            self.reading = Some(Reading::new(key, *start));
        }
    }

    fn read(&mut self, now: f64) {
        let (Some(note), Some(reading)) = (self.notes.back(), &mut self.reading) else {
            return;
        };
        let Some(cents) = note.mean(now) else {
            return;
        };
        reading.cents = Some(cents);
        reading.tuned = Some(Tuned::of(cents, reading.tuned));
        self.read_at = now;
    }

    /// The stream had a hole. Nobody knows how the note went on.
    pub(super) fn disconnect(&mut self) {
        if let Some(note) = self.notes.back_mut() {
            note.end.get_or_insert(note.last());
        }
    }

    /// Forgets the reading. The lines of the notes stay.
    pub(super) fn forget(&mut self) {
        self.reading = None;
        self.played = false;
    }

    pub fn sounds(&self) -> bool {
        self.notes.back().is_some_and(|note| note.end.is_none())
    }

    /// Whether the last note is over. A dropout of a moment is still a part of
    /// it.
    pub fn over(&self, now: f64) -> bool {
        self.quiet(now).is_some_and(|quiet| quiet >= DROPOUT)
    }

    /// For how long the last note has been over.
    pub fn quiet(&self, now: f64) -> Option<f64> {
        let end = self.notes.back()?.end;
        Some(end.map_or(0.0, |end| now - end))
    }

    /// The last reading, while its note sounds and a little longer.
    pub fn reading(&self, now: f64) -> Option<Reading> {
        let recent = self.quiet(now).is_some_and(|quiet| quiet < STAYS);
        self.reading.filter(|_| recent && self.played)
    }
}

#[cfg(test)]
mod singing;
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
                let value = value.map(|(note, cents)| f64::from(note) * 100.0 + cents);
                pitch.hear(value, f64::from(line) / 20.0);
                line += 1;
            }
        }
        (pitch, f64::from(line - 1) / 20.0)
    }

    fn reading(values: &[(usize, Option<(u8, f64)>)]) -> Reading {
        let (pitch, now) = heard(values);
        pitch.reading(now).expect("a reading")
    }

    fn keys(pitch: &Pitch) -> Vec<u8> {
        pitch.notes.iter().map(|note| note.key).collect()
    }

    #[test]
    fn only_a_note_that_holds_earns_the_tuner() {
        let short: Vec<_> = (30..40).map(|key| (6, Some((2 * key, 0.0)))).collect();
        let note = |lines| (lines, Some((60, 0.0)));
        for (name, values, want) in [
            ("a fast run", short, false),
            ("a short note", vec![note(10)], false),
            ("a held note", vec![note(11)], true),
            ("a breath", vec![note(11), (50, None), note(2)], true),
            (
                "a cough long after",
                vec![note(11), (70, None), note(2)],
                false,
            ),
        ] {
            assert_eq!(heard(&values).0.played, want, "{name}");
        }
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
    fn the_color_starts_again_with_another_note_or_after_a_long_rest() {
        let since = |rest: usize, key: u8| {
            let note = |key| (20, Some((key, -18.0)));
            reading(&[note(45), (rest, None), note(key)]).since
        };
        assert_eq!(since(6, 45), 0.0, "the same note");
        assert_eq!(since(6, 47), 1.3, "another note");
        assert_eq!(since(70, 45), 4.5, "after a rest");
    }

    #[test]
    fn a_note_is_over_only_after_a_dropout_could_end() {
        let (pitch, now) = heard(&[(20, Some((60, 0.0))), (1, None)]);
        let over = [0.0, 0.05, 0.14, 0.16, 2.0].map(|later| pitch.over(now + later));
        assert_eq!(over, [false, false, false, true, true]);
        assert!(!Pitch::default().over(0.0));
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
        let past = [(20, Some((60, 49.0))), (20, Some((61, -35.0)))];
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

    /// The number is at most a quarter of a second old, and the words are
    /// never older than the pitch.
    #[test]
    fn the_words_change_as_soon_as_the_pitch_crosses_the_middle() {
        let slide = (0..40).map(|line| (1, Some((60, f64::from(line - 20) * 1.5))));
        let slide: Vec<_> = [(20, Some((60, -30.0)))].into_iter().chain(slide).collect();
        let mut seen = Vec::new();
        for lines in 12..=slide.len() {
            let (pitch, now) = heard(&slide[..lines]);
            let reading = pitch.reading(now).unwrap();
            let cents = pitch.notes[0].mean(now).unwrap();
            let tuned = reading.tuned.unwrap();
            assert_eq!(Tuned::of(cents, Some(tuned)), tuned, "{cents}");
            assert_eq!(Tuned::of(reading.cents.unwrap(), Some(tuned)), tuned);
            seen.push(tuned);
        }
        seen.dedup();
        assert_eq!(seen, [Tuned::Flat, Tuned::In, Tuned::Sharp]);
    }

    #[test]
    fn a_reading_stays_three_seconds_after_its_note() {
        let (pitch, now) = heard(&[(20, Some((60, 0.0))), (1, None)]);
        assert_eq!(pitch.quiet(now), Some(0.0));
        assert!(pitch.reading(now + 2.9).is_some());
        assert!(pitch.reading(now + 3.1).is_none());
        assert!(Pitch::default().reading(0.0).is_none());
    }

    #[test]
    fn a_hole_in_the_stream_ends_a_note_at_its_last_value() {
        let (mut pitch, now) = heard(&[(20, Some((60, 0.0)))]);
        pitch.disconnect();
        assert_eq!(pitch.notes[0].end, Some(now));
        pitch.hear(Some(6000.0), now + 90.0);
        assert_eq!(pitch.notes.len(), 1, "the old note is gone");
        assert!(pitch.sounds());
    }
}
