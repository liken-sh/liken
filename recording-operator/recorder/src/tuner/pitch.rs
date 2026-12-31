//! The pitch of one channel, from its samples. Nothing here does any I/O.
//!
//! The detector works in two steps. The first one finds the period of the sound
//! ([`period`](super::period)). It hears the right octave also when the fundamental is
//! weak, but it is too coarse for a tuner: another string that still rings moves the
//! period by many cents. So the second step measures each of the lowest partials alone
//! ([`partial`](super::partial)). The phase of a partial moves on between two moments, and
//! that gives its frequency to a fraction of a cent.

use std::f64::consts::PI;
use std::time::Duration;

use super::partial::{Look, Partial};
use super::period::FINE_LAGS;

/// The low B of a five-string bass is 30.87 Hz, and a high C of a trumpet or a violin
/// 2093 Hz. The limits leave room for one that is off.
pub(super) const LOWEST_PITCH: f64 = 29.5;
pub(super) const HIGHEST_PITCH: f64 = 2200.0;

/// The lowest sample rate that the detector works at.
pub(super) const PITCH_RATE: u32 = 8000;

/// How much sound the detector needs for the lowest note.
const PITCH_SPAN: Duration = Duration::from_millis(256);

/// In dBFS. The noise of a preamplifier is below it.
pub(super) const QUIETEST_NOTE: f64 = -55.0;

/// In decibels for each [`FALL_SPAN`]. The tail of a drum falls faster than any open
/// string.
const STEEPEST_FALL: f64 = 5.0;
const FALL_SPAN: Duration = Duration::from_millis(64);

/// How many partials the pitch is made of.
pub(super) const COUNTED_PARTIALS: usize = 5;

/// In hertz. The low-pass filter weakens what is above it.
pub(super) const HIGHEST_PARTIAL: f64 = 3000.0;

/// Relative to the strongest partial.
const FAINTEST_PARTIAL: f64 = 0.05;

/// Half of the inharmonicity of a very stiff string. [`STIFFNESS_DOUBT`] keeps a doubtful
/// line flat.
const HIGHEST_STIFFNESS: f64 = 0.0002;
const STIFFNESS_DOUBT: f64 = 10.0;

/// How much weaker than its strongest partial the pitch itself is at most when one string
/// or one pipe sounds, as a ratio. The low notes of a trumpet have a third of it.
const LOWEST_STRING: f64 = 0.05;

/// Finds one pitch in a window of samples. It keeps its buffers between two calls.
pub struct Detector {
    pub(super) rate: f64,
    factor: usize,
    low_pass: Vec<f64>,
    looks: Vec<Look>,
    /// The samples at the lower rate.
    pub(super) sound: Vec<f64>,
    /// The samples half a step later. The older part is empty, because only the search
    /// for a short period needs them.
    pub(super) between: Vec<f64>,
    /// How well the sound agrees with itself at each lag.
    pub(super) repeat: Vec<f64>,
    /// The window as it came.
    raw: Vec<f64>,
}

impl Detector {
    /// A detector for samples at a rate in hertz.
    pub fn new(rate: u32) -> Self {
        let factor = (2 * (rate / (2 * PITCH_RATE))).max(2) as usize;
        let low_rate = f64::from(rate) / factor as f64;
        let mut detector = Self {
            rate: low_rate,
            factor,
            low_pass: low_pass(factor),
            looks: Vec::new(),
            sound: Vec::new(),
            between: Vec::new(),
            repeat: vec![0.0; FINE_LAGS + (low_rate / LOWEST_PITCH) as usize + 2],
            raw: Vec::new(),
        };
        detector.sound = vec![0.0; detector.samples(PITCH_SPAN)];
        detector.between = detector.sound.clone();
        detector.raw = vec![0.0; detector.window()];
        detector.looks = [48, 64, 96, 128, 192]
            .map(|length| Look::new(detector.samples(Duration::from_millis(length))))
            .into();
        detector
    }

    /// How many samples at the lower rate are in a time.
    pub(super) fn samples(&self, span: Duration) -> usize {
        (self.rate * span.as_secs_f64()) as usize
    }

    /// How many samples [`detect`](Self::detect) needs.
    pub fn window(&self) -> usize {
        (self.sound.len() - 1) * self.factor + self.factor / 2 + self.low_pass.len()
    }

    /// The pitch at the end of the samples in hertz, or `None` when they have no single
    /// one.
    pub fn detect(&mut self, samples: &[f32]) -> Option<f64> {
        let start = samples.len().checked_sub(self.window())?;
        self.load(&samples[start..]);
        let level = self.level(0);
        if level < QUIETEST_NOTE || self.level(1) - level > STEEPEST_FALL {
            return None;
        }
        let candidates = self.periods();
        let octave = self.octave(&candidates)?;
        let hertz = self.refine(octave)?;
        ((LOWEST_PITCH..=HIGHEST_PITCH).contains(&hertz) && !is_mains(hertz)).then_some(hertz)
    }

    /// Takes the samples at the lower rate, without their mean.
    fn load(&mut self, samples: &[f32]) {
        for (raw, sample) in self.raw.iter_mut().zip(samples) {
            *raw = f64::from(*sample);
        }
        let mut mean = 0.0;
        for (index, sound) in self.sound.iter_mut().enumerate() {
            *sound = dot(&self.low_pass, &self.raw[index * self.factor..]);
            mean += *sound;
        }
        mean /= self.sound.len() as f64;
        for sound in &mut self.sound {
            *sound -= mean;
        }
        for index in self.first_between()..self.between.len() {
            let start = index * self.factor + self.factor / 2;
            self.between[index] = dot(&self.low_pass, &self.raw[start..]) - mean;
        }
    }

    /// The level of one [`FALL_SPAN`] in dBFS, counted from the newest.
    fn level(&self, before: usize) -> f64 {
        let length = self.samples(FALL_SPAN);
        let end = self.sound.len() - before * length;
        let span = &self.sound[end - length..end];
        decibels(dot(span, span) / length as f64)
    }

    /// The pitch of the partials near multiples of `hertz`.
    ///
    /// Partial n of a stiff string is sharp by a share that grows with n*n-1. So the pitch
    /// is where a line through the partials begins. A partial counts by its power and by
    /// how precisely it gives the pitch.
    pub(super) fn refine(&self, hertz: f64) -> Option<f64> {
        let partials = self.lowest_partials(hertz);
        let strongest = strongest(&partials);
        let (mut weights, mut x, mut y, mut xx, mut xy) = (0.0, 0.0, 0.0, 0.0, 0.0);
        for (index, partial) in partials.iter().enumerate() {
            let number = (index + 1) as f64;
            if partial.strength == 0.0
                || partial.strength < FAINTEST_PARTIAL * strongest
                || !partial.is_near(hertz * number, 0.045)
            {
                continue;
            }
            let mut weight = (partial.strength * number / strongest).powi(2);
            if is_near_mains(partial.hertz, 6.0) {
                // Its hum pulls the partial.
                weight /= 10.0;
            }
            let (sharp, off) = (number * number - 1.0, partial.hertz / number / hertz - 1.0);
            weights += weight;
            x += weight * sharp;
            y += weight * off;
            xx += weight * sharp * sharp;
            xy += weight * sharp * off;
        }
        if weights == 0.0 {
            return None;
        }
        let stiffness = (xy - x * y / weights) / (xx - x * x / weights + STIFFNESS_DOUBT * weights);
        let stiffness = stiffness.clamp(0.0, HIGHEST_STIFFNESS);
        Some(hertz * (1.0 + (y - stiffness * x) / weights))
    }

    /// Whether the pitch of [`detect`](Self::detect) is one that nobody plays. The strings
    /// of a chord repeat together after the time of a much lower note, and the detector
    /// finds that one: C, E, and G in the middle of a guitar repeat like a C two octaves
    /// below. No partial is there.
    pub fn is_several(&self, hertz: f64) -> bool {
        let partials = self.lowest_partials(hertz);
        partials[0].strength < LOWEST_STRING * strongest(&partials)
    }

    /// The partials that a pitch is made of. One above [`HIGHEST_PARTIAL`] has no strength.
    fn lowest_partials(&self, hertz: f64) -> [Partial; COUNTED_PARTIALS] {
        let look = self.look_for(hertz);
        std::array::from_fn(|index| {
            let at = hertz * (index + 1) as f64;
            if at < HIGHEST_PARTIAL {
                look.partial(&self.sound, self.rate, at)
            } else {
                Partial::default()
            }
        })
    }

    /// The shortest look that keeps the partials of a pitch, and the string next to it,
    /// apart. That is 8 periods. A longer one would hide the vibrato of a player.
    pub(super) fn look_for(&self, hertz: f64) -> &Look {
        let long_enough = |look: &&Look| look.length as f64 >= 8.0 * self.rate / hertz;
        let longest = &self.looks[self.looks.len() - 1];
        self.looks.iter().find(long_enough).unwrap_or(longest)
    }
}

fn strongest(partials: &[Partial]) -> f64 {
    partials.iter().map(|p| p.strength).fold(0.0, f64::max)
}

/// A filter that keeps what is below 3 kHz, and takes away what the lower sample rate can't
/// have.
fn low_pass(factor: usize) -> Vec<f64> {
    let length = 6 * factor + 1;
    let middle = (length - 1) as f64 / 2.0;
    let mut taps: Vec<f64> = (0..length)
        .map(|index| {
            let at = (index as f64 - middle) / factor as f64;
            let window = 0.5 + 0.5 * (2.0 * PI * at / 7.0).cos();
            let turn = 0.75 * PI * at;
            if turn == 0.0 {
                window
            } else {
                window * (turn.sin() / turn)
            }
        })
        .collect();
    let sum: f64 = taps.iter().sum();
    for tap in &mut taps {
        *tap /= sum;
    }
    taps
}

/// The sum of the products of `a` with the start of `b`. The detector spends much of its
/// time here, and several products in each step are faster.
pub(super) fn dot(a: &[f64], b: &[f64]) -> f64 {
    let mut sums = [0.0; 4];
    let (blocks, rest) = a.as_chunks::<8>();
    let (others, other_rest) = b[..a.len()].as_chunks::<8>();
    for (x, y) in blocks.iter().zip(others) {
        for (lane, sum) in sums.iter_mut().enumerate() {
            *sum += x[lane] * y[lane] + x[lane + 4] * y[lane + 4];
        }
    }
    for (x, y) in rest.iter().zip(other_rest) {
        sums[0] += x * y;
    }
    sums[0] + sums[1] + sums[2] + sums[3]
}

/// The level of a mean power.
pub(super) fn decibels(power: f64) -> f64 {
    10.0 * (power + 1e-15).log10()
}

/// Whether a pitch is the hum of the mains or of one of its two next harmonics. An amplifier
/// that is left on can hum as loud as somebody plays, so the level says nothing. At the usual
/// pitches of A4, no note in tune is this close to one of them.
fn is_mains(hertz: f64) -> bool {
    [50.0, 60.0, 100.0, 120.0, 150.0, 180.0]
        .iter()
        .any(|hum| (hertz - hum).abs() <= 0.3)
}

fn is_near_mains(hertz: f64, distance: f64) -> bool {
    (hertz - 50.0).abs() < distance || (hertz - 60.0).abs() < distance
}
