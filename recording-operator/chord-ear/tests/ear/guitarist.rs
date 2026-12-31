//! A guitar that is played by one hand on six strings, with the other one on the frets.

use super::RATE;
use super::band::{Band, add, at_level, steps};

const OPEN: [usize; 6] = [40, 45, 50, 55, 59, 64];

/// How often each chord comes in a key, as steps of it: I, V, IV and vi most, then ii and iii.
const OFTEN: [(usize, f64); 6] = [
    (0, 0.28),
    (7, 0.21),
    (5, 0.2),
    (12 + 9, 0.16),
    (12 + 2, 0.09),
    (12 + 4, 0.06),
];

pub struct Guitarist {
    band: Band,
    /// What each string sounds like so far.
    strings: [Vec<f64>; 6],
    pub struck: Vec<Strike>,
    ring: f64,
    bright: f64,
}

/// When the strings are struck, and what they are then: a chord, or one note alone.
#[derive(Clone, Copy)]
pub struct Strike {
    pub at: f64,
    pub chord: Option<usize>,
}

/// The note of each string, or 0 for one that's silent.
pub type Held = [usize; 6];

impl Guitarist {
    pub fn new(seed: u64) -> Self {
        let mut band = Band::new(seed);
        band.cents = band.uniform(-0.1, 0.1);
        let (ring, bright) = (band.uniform(0.995, 0.9985), band.uniform(0.3, 0.8));
        Self {
            band,
            strings: Default::default(),
            struck: Vec::new(),
            ring,
            bright,
        }
    }

    /// Plays a note on a string from a moment to another one. A string has one note at a time, and a
    /// hand that leaves it stops it.
    fn pluck(&mut self, number: usize, note: usize, from: f64, to: f64, loud: f64) {
        const FADE: usize = 240;
        let off = note as f64 + self.band.normal() * 0.03;
        let mut sound = self.band.pluck(
            off,
            ((to - from) * RATE as f64) as usize + FADE,
            self.ring,
            self.bright,
        );
        for (i, value) in sound.iter_mut().rev().take(FADE).enumerate() {
            *value *= i as f64 / FADE as f64;
        }
        let first = (from * RATE as f64) as usize;
        let line = &mut self.strings[number];
        for (i, value) in line.iter_mut().skip(first).enumerate() {
            *value *= (-(i as f64) / 60.0).exp();
        }
        line.resize(line.len().max(first + sound.len()), 0.0);
        add(line, &sound, first, loud);
    }

    /// Where the fingers are for a chord.
    fn hold(&mut self, chord: usize) -> Held {
        loop {
            // Until every note of the chord has a string.
            let (capo, begun) = (self.band.below(6), self.band.below(2));
            let mut out = Held::default();
            for (number, open) in OPEN.into_iter().enumerate() {
                let can: Vec<usize> = (open + capo..open + capo + 4)
                    .filter(|note| {
                        let step = (note + 12 - chord % 12) % 12;
                        let begins = step == 0 && number >= begun;
                        steps(chord).contains(&step) && (begins || out.iter().any(|&held| held > 0))
                    })
                    .collect();
                if !can.is_empty() {
                    out[number] = self.band.pick(&can);
                }
            }
            let has = |step| {
                out.iter()
                    .any(|&note| note > 0 && note % 12 == (chord % 12 + step) % 12)
            };
            if steps(chord).into_iter().all(has) {
                return out;
            }
        }
    }

    /// Strikes all strings of a chord within a few hundredths of a second.
    pub fn strum(&mut self, held: Held, at: f64, to: f64, up: bool) {
        let (apart, loud) = (self.band.uniform(0.003, 0.012), self.band.uniform(0.6, 1.0));
        for i in 0..6 {
            let number = if up { 5 - i } else { i };
            if held[number] > 0 {
                let loud = loud * self.band.uniform(0.7, 1.0);
                self.pluck(number, held[number], at + i as f64 * apart, to, loud);
            }
        }
    }

    /// Strums or picks chords, each for one or two bars of a tempo.
    pub fn chords(&mut self, count: usize, picked: bool) {
        let beat = 60.0 / self.band.uniform(70.0, 140.0);
        let key = self.band.below(12);
        let (mut in_key, mut at) = (usize::MAX, 0.5);
        for _ in 0..count {
            let before = in_key;
            while in_key == before {
                in_key = OFTEN[self.band.weighted(&OFTEN.map(|(_, often)| often))].0;
            }
            let chord = (in_key % 12 + key) % 12 + in_key / 12 * 12;
            self.struck.push(Strike {
                at,
                chord: Some(chord),
            });
            let (held, beats) = (self.hold(chord), self.band.pick(&[2, 4, 4]));
            let end = at + beats as f64 * beat;
            let sounding: Vec<usize> = (0..6).filter(|&number| held[number] > 0).collect();
            for eighth in 0..2 * beats {
                let now = at + eighth as f64 * beat / 2.0;
                if picked {
                    // The thumb begins on the lowest string, and the fingers follow.
                    let finger = if eighth == 0 {
                        0
                    } else {
                        (eighth * 2 + eighth / 4) % sounding.len()
                    };
                    let number = sounding[finger];
                    let loud = self.band.uniform(0.6, 1.0);
                    self.pluck(number, held[number], now, end, loud);
                } else if eighth % 2 == 0 || self.band.below(2) == 0 {
                    self.strum(held, now, end, eighth % 2 == 1);
                }
            }
            at = end;
        }
        self.struck.push(Strike { at, chord: None });
    }

    /// Plays notes of a scale, one after the other.
    pub fn melody(&mut self, count: usize) {
        let (key, mut step, mut at) = (self.band.below(12), 10 + self.band.below(5), 0.5);
        let pace = self.band.uniform(0.2, 0.7);
        for _ in 0..count {
            let on: isize = self.band.pick(&[-2, -1, -1, 1, 1, 2, 3, -3]);
            step = step.saturating_add_signed(on).min(20);
            let mut note = 40 + key + step / 7 * 12 + [0, 2, 4, 5, 7, 9, 11][step % 7];
            while note > 76 {
                note -= 12;
            }
            let length = pace * self.band.pick(&[1.0, 1.0, 2.0]);
            let loud = self.band.uniform(0.6, 1.0);
            self.pluck(((note - 40) / 5).min(5), note, at, at + length, loud);
            self.struck.push(Strike { at, chord: None });
            at += length;
        }
        self.struck.push(Strike { at, chord: None });
    }

    /// Plays some notes one after the other, and then a chord.
    pub fn chord_after_melody(&mut self) {
        self.melody(8);
        let at = self.struck.pop().map_or(0.0, |end| end.at);
        let chord = self.band.below(24);
        let held = self.hold(chord);
        self.strum(held, at, at + 1.5, false);
        self.struck.extend([
            Strike {
                at,
                chord: Some(chord),
            },
            Strike {
                at: at + 1.5,
                chord: None,
            },
        ]);
    }

    /// What a microphone in front of the guitar hears.
    pub fn sound(&mut self) -> Vec<f32> {
        let longest = self.strings.iter().map(Vec::len).max().unwrap_or(0);
        let mut out: Vec<f64> = (0..longest).map(|_| self.band.normal() * 3e-4).collect();
        for line in &self.strings {
            add(&mut out, line, 0, 1.0);
        }
        at_level(&out, 0.5)
    }
}
