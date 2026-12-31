//! Follows the chords. A name depends on the sound, on the chord before, and on the key.

use super::keys::{KEYS, Keys};

/// The 12 major chords and then the 12 minor ones. `NO_CHORD` is the state after them.
pub(super) const CHORDS: usize = 24;
pub(super) const NO_CHORD: usize = CHORDS;
pub(super) const STATES: usize = CHORDS + 1;
const KEY_COUNT: usize = 12;

/// How many frames the filter goes back when something new arrives. A name can change until then:
/// 1.5 s.
pub(super) const LOOK_BACK: usize = 15;

/// How much one frame counts. Neighbors hear mostly the same sound, so it's less than 1.
pub(super) const TRUST: f64 = 0.3;

/// How much noise without a chord counts, against a chord, and how much silence does.
const QUIETLY: f64 = 0.02;
const SILENTLY: f64 = 8.0;

/// The chance that the music stays in its key for a frame.
const KEY_STAYS: f64 = 0.9998;

/// The share of changes that lead to no chord.
const TO_SILENCE: f64 = 0.03;

/// How likely each chord is, or how much each counts.
pub(super) type Likely = [f64; STATES];

/// How likely each chord is in each of 12 keys. A minor song has the key of its relative major,
/// because both have the same chords.
type Belief = [Likely; KEY_COUNT];

const NOTHING: Likely = [0.0; STATES];

/// One frame: what the filter believed then, how well each chord fits the sound, and how likely a
/// change was.
#[derive(Clone)]
struct Step {
    belief: Belief,
    fits: Likely,
    change: f64,
}

pub(super) struct Filter {
    keys: &'static Keys,
    /// Each chord as a step of each key: 0 is I, 7 is V, and 21 is vi.
    in_key: [[usize; CHORDS]; KEY_COUNT],
    past: Vec<Step>,
    count: usize,
    /// Before any sound.
    start: Belief,
}

impl Filter {
    /// Returns a filter that goes this many frames back.
    pub fn new(back: usize) -> Self {
        let keys = &*KEYS;
        let in_key: [[usize; CHORDS]; KEY_COUNT] = std::array::from_fn(|key| {
            std::array::from_fn(|chord| (chord % 12 + 12 - key) % 12 + chord / 12 * 12)
        });
        let start = in_key.map(|in_key| {
            let mut start = [0.1 / KEY_COUNT as f64; STATES];
            for (start, step) in start.iter_mut().zip(in_key) {
                *start = keys.usual[step] * 0.9 / KEY_COUNT as f64;
            }
            start
        });
        let step = Step {
            belief: [NOTHING; KEY_COUNT],
            fits: NOTHING,
            change: 0.0,
        };
        Self {
            keys,
            in_key,
            past: vec![step; back + 1],
            count: 0,
            start,
        }
    }

    pub fn reset(&mut self) {
        self.count = 0;
    }

    /// Forgets the frames from this one on, so that they can be heard again. It has to be one that
    /// `back` still reaches.
    pub fn rewind(&mut self, frame: usize) {
        self.count = frame;
    }

    /// Returns what comes after `from` when the chord changes.
    fn follow(&self, key: usize, from: &Likely) -> Likely {
        let in_key = &self.in_key[key];
        let mut to = NOTHING;
        for chord in 0..CHORDS {
            let row = &self.keys.follows[in_key[chord]];
            let weight = from[chord] * (1.0 - TO_SILENCE);
            for then in 0..CHORDS {
                to[then] += weight * row[in_key[then]];
            }
            to[NO_CHORD] += from[chord] * TO_SILENCE;
        }
        for then in 0..CHORDS {
            to[then] += from[NO_CHORD] * self.keys.usual[in_key[then]];
        }
        to
    }

    /// The same backwards: how well a chord leads to what came after it.
    fn lead(&self, key: usize, after: &Likely) -> Likely {
        let in_key = &self.in_key[key];
        let mut out = NOTHING;
        for chord in 0..CHORDS {
            let row = &self.keys.follows[in_key[chord]];
            let mut sum = 0.0;
            for then in 0..CHORDS {
                sum += row[in_key[then]] * after[then];
            }
            out[chord] = sum * (1.0 - TO_SILENCE) + after[NO_CHORD] * TO_SILENCE;
            out[NO_CHORD] += self.keys.usual[in_key[chord]] * after[chord];
        }
        out
    }

    /// Takes how well each chord fits a frame, as logarithms that count in full, and the chance that
    /// the chord changed since the last one.
    pub fn hear(&mut self, fits: &[f64; CHORDS], quiet: bool, change: f64) {
        let mut now = [if quiet { SILENTLY } else { QUIETLY }; STATES];
        let mut sum = 0.0;
        for (now, fit) in now.iter_mut().zip(fits) {
            *now = fit.exp();
            sum += *now;
        }
        for now in &mut now[..CHORDS] {
            *now /= sum;
        }
        // The first frame can have changed too, so that all starts are alike.
        let before = if self.count == 0 {
            &self.start
        } else {
            &self.past[(self.count - 1) % self.past.len()].belief
        };
        let belief = self.advance(before, &now, change);
        let slot = self.count % self.past.len();
        self.past[slot] = Step {
            belief,
            fits: now,
            change,
        };
        self.count += 1;
    }

    /// How likely each chord is that began after a frame, when a change was as likely as this. The
    /// filter itself stays as it is. There's no frame before the first one.
    pub fn expect(&self, frame: Option<usize>, change: f64, fits: &[f64; CHORDS]) -> Likely {
        let believed = frame.map_or(&self.start, |frame| {
            &self.past[frame % self.past.len()].belief
        });
        let fits = fits.map(f64::exp);
        let mut out = NOTHING;
        let mut sum = 0.0;
        for (key, before) in believed.iter().enumerate() {
            let changed = self.follow(key, before);
            for chord in 0..CHORDS {
                let value =
                    ((1.0 - change) * before[chord] + change * changed[chord]) * fits[chord];
                out[chord] += value;
                sum += value;
            }
        }
        for out in &mut out[..CHORDS] {
            *out /= sum;
        }
        out
    }

    fn advance(&self, before: &Belief, fits: &Likely, change: f64) -> Belief {
        let mut after = [NOTHING; KEY_COUNT];
        let mut mean = NOTHING;
        for (key, before) in before.iter().enumerate() {
            let changed = self.follow(key, before);
            for chord in 0..STATES {
                after[key][chord] = (1.0 - change) * before[chord] + change * changed[chord];
                mean[chord] += after[key][chord] / KEY_COUNT as f64;
            }
        }
        let mut sum = 0.0;
        for after in &mut after {
            for chord in 0..STATES {
                after[chord] =
                    (KEY_STAYS * after[chord] + (1.0 - KEY_STAYS) * mean[chord]) * fits[chord];
                sum += after[chord];
            }
        }
        for value in after.as_flattened_mut() {
            *value /= sum;
        }
        after
    }

    /// Gives how likely each chord is in the last frames, from the newest one back, with all that was
    /// heard since. It stops at the first frame, or when it has gone as far as it can.
    pub fn back(&self, mut tell: impl FnMut(usize, &Likely)) {
        let mut after = [[1.0; STATES]; KEY_COUNT];
        for ago in 0..self.past.len().min(self.count) {
            let at = &self.past[(self.count - 1 - ago) % self.past.len()];
            let mut likely = NOTHING;
            let mut sum = 0.0;
            for (belief, after) in at.belief.iter().zip(&after) {
                for chord in 0..STATES {
                    let value = belief[chord] * after[chord];
                    likely[chord] += value;
                    sum += value;
                }
            }
            tell(ago, &likely.map(|value| value / sum));
            let mut most = 0.0f64;
            for (key, after) in after.iter_mut().enumerate() {
                for chord in 0..STATES {
                    after[chord] *= at.fits[chord];
                }
                let led = self.lead(key, after);
                for chord in 0..STATES {
                    after[chord] = (1.0 - at.change) * after[chord] + at.change * led[chord];
                    most = most.max(after[chord]);
                }
            }
            for value in after.as_flattened_mut() {
                *value /= most;
            }
        }
    }

    /// What usually follows a chord in the keys that the filter believes in.
    pub fn usually(&self, chord: usize) -> [f64; CHORDS] {
        let mut out = [0.0; CHORDS];
        if self.count == 0 || chord == NO_CHORD {
            return out;
        }
        let belief = &self.past[(self.count - 1) % self.past.len()].belief;
        for (belief, in_key) in belief.iter().zip(&self.in_key) {
            let sum: f64 = belief.iter().sum();
            for (out, &then) in out.iter_mut().zip(in_key) {
                *out += sum * self.keys.follows[in_key[chord]][then];
            }
        }
        out
    }
}
