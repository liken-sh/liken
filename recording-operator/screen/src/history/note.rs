//! One note of a voice or an instrument: its attack, drift and vibrato.

use super::{KEPT, tuned::Tuned};

/// How long a note has to hold to count as played, in seconds. It is what
/// `control` takes for somebody who plays. A drum or a cough doesn't hold
/// that long.
pub const HOLDS: f64 = 0.5;

/// The start of a note slides, so it doesn't count in a mean, in seconds.
pub const ATTACK: f64 = 0.1;

/// The reading is the mean over this time, in seconds. It has two turns of a
/// vibrato, whose middle is the pitch that people hear.
pub const MEAN: f64 = 0.4;

#[derive(Debug, Clone, PartialEq)]
pub struct Note {
    /// The MIDI number.
    pub key: u8,
    /// Seconds, and cents above the note. Only what the page can show is
    /// here, because somebody can hold a drone for an hour.
    pub points: Vec<(f64, f64)>,
    pub end: Option<f64>,
    pub tuned: Tuned,
    began: f64,
    /// The sum and the number of all values after the attack.
    held: (f64, f64),
}

/// The mean of the last moments before `at`.
///
/// The weight of a value falls to both ends, because a plain mean of a
/// vibrato moves with it unless it covers whole turns.
pub fn mean(points: &[(f64, f64)], at: f64) -> Option<f64> {
    let index = |second: f64| points.partition_point(|(t, _)| *t < second);
    let points = points.get(index(at - MEAN - 0.001)..index(at + 0.001))?;
    let weight = |t: f64| {
        let angle = (t - at + MEAN / 2.0) / (MEAN + 0.1) * std::f64::consts::PI;
        angle.cos().powi(2)
    };
    let (sum, weights) = points
        .iter()
        .fold((0.0, 0.0), |(sum, weights), (t, value)| {
            (sum + weight(*t) * value, weights + weight(*t))
        });
    (weights > 0.0).then(|| sum / weights)
}

impl Note {
    pub fn new(key: u8, at: f64, cents: f64) -> Self {
        let mut note = Self {
            key,
            points: Vec::new(),
            end: None,
            tuned: Tuned::default(),
            began: at,
            held: (0.0, 0.0),
        };
        note.push(at, cents);
        note
    }

    pub fn push(&mut self, at: f64, cents: f64) {
        let old = self.points.partition_point(|(t, _)| *t < at - KEPT);
        self.points.drain(..old);
        self.points.push((at, cents));
        self.end = None;
        self.count(at, cents, 1.0);
        let mean = self.mean(at);
        self.tuned.hear(mean, at);
    }

    fn count(&mut self, at: f64, cents: f64, times: f64) {
        if at > self.held_from() {
            self.held.0 += times * cents;
            self.held.1 += times;
        }
    }

    fn held_from(&self) -> f64 {
        self.began + ATTACK - 0.001
    }

    /// Takes the last values away, which belong to the next note. It is over
    /// where they start.
    pub fn cut(&mut self, count: usize) -> Vec<(f64, f64)> {
        let cut = self.points.split_off(self.points.len() - count);
        for (at, cents) in &cut {
            self.count(*at, *cents, -1.0);
        }
        self.end = cut.first().map(|(at, _)| *at);
        cut
    }

    /// The same sound under the name of another note.
    pub fn rename(&mut self, key: u8) {
        let points = std::mem::take(&mut self.points);
        let off = (f64::from(self.key) - f64::from(key)) * 100.0;
        let mut points = points.into_iter().map(|(at, cents)| (at, cents + off));
        let Some((at, cents)) = points.next() else {
            return;
        };
        *self = Self::new(key, at, cents);
        points.for_each(|(at, cents)| self.push(at, cents));
    }

    pub fn start(&self) -> f64 {
        self.began
    }

    pub fn last(&self) -> f64 {
        self.points.last().map_or(self.began, |(at, _)| *at)
    }

    /// Whether it held long enough to count as played.
    pub fn holds(&self) -> bool {
        self.last() - self.began >= HOLDS - 0.001
    }

    /// The mean of the last moments before `at`, which a reading at that
    /// second shows. There is none in the attack.
    pub fn mean(&self, at: f64) -> Option<f64> {
        let held = self.points.partition_point(|(t, _)| *t <= self.held_from());
        mean(&self.points[held..], at)
    }

    /// The middle of the pitch around `at`. At the end of the note it is the
    /// same as [`Note::mean`], so a line of it ends at the reading.
    pub fn middle(&self, at: f64) -> Option<f64> {
        let first = self.start() + ATTACK + MEAN;
        self.mean((at + MEAN / 2.0).max(first).min(self.last()))
    }

    /// How far a note that is over was off, when it held long enough to hear
    /// that.
    pub fn result(&self) -> Option<f64> {
        let held = self.end? - self.began >= HOLDS && self.held.1 > 0.0;
        held.then(|| self.held.0 / self.held.1)
    }
}
