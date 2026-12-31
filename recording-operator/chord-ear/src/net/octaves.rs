//! Sound becomes frames with three numbers for each semitone.
//!
//! The highest octave has 36 filters, and each octave below has the same ones, with the sound at
//! half the rate. So a low note has a long filter, and all of them cost little.

use std::f64::consts::PI;

use super::memory::dot;
use super::{BINS, RATE};

const OCTAVES: usize = 7;
pub(crate) const IN_OCTAVE: usize = BINS / OCTAVES;
const LOWEST_TONE: f64 = 32.70319566257483; // C1

/// How many samples on each side count when the rate is halved.
const HALVES: usize = 31;

/// How much sound each octave keeps. It has space for the longest filter, and the oldest part goes
/// when the end is reached.
const WAVE_KEPT: usize = 2048;

/// How many frames can have some octaves and still wait for the lowest one, whose filters hear
/// 0.8 s before and after the middle of a frame.
const FRAMES_OPEN: usize = 64;

/// A filter for one bin. It is as long before its middle as after it, and the numbers on both
/// sides are the same, or the opposite.
struct Tone {
    middle: f32,
    /// From the sample beside the middle on.
    even: Vec<f32>,
    odd: Vec<f32>,
}

impl Tone {
    fn new(index: usize) -> Self {
        let frequency =
            LOWEST_TONE * f64::powf(2.0, (OCTAVES - 1) as f64 + index as f64 / IN_OCTAVE as f64);
        let length = f64::from(RATE) / frequency / (f64::powf(2.0, 1.0 / IN_OCTAVE as f64) - 1.0);
        let reach = (length / 2.0) as usize;
        let shape: Vec<f64> = (1..=reach)
            .map(|at| 0.5 + 0.5 * (2.0 * PI * at as f64 / length).cos())
            .collect();
        let sum = shape.iter().fold(1.0, |sum, value| sum + 2.0 * value);
        let side = |of: fn(f64) -> f64| {
            let turn = 2.0 * PI * frequency / f64::from(RATE);
            let each = |(at, value): (usize, &f64)| {
                (value * of(turn * (at + 1) as f64) * length.sqrt() / sum) as f32
            };
            shape.iter().enumerate().map(each).collect()
        };
        Self {
            middle: (length.sqrt() / sum) as f32,
            even: side(f64::cos),
            odd: side(f64::sin),
        }
    }
}

/// Hears 12 semitones, at a rate of its own.
struct Octave {
    wave: Vec<f32>,
    /// The number of the sample at the start of `wave`.
    first: isize,
    hop: isize,
    scale: f32,
    /// The next frame.
    next: isize,
    /// The next sample for the octave below. The lowest octave has none, and stays at 0.
    half: isize,
}

impl Octave {
    /// Puts a sample at the end. When there's no space, the samples that no filter needs any more
    /// go. That's never close to the start, because an octave measures a frame as soon as it can.
    fn add(&mut self, sample: f32, reach: isize, lowest: bool) {
        if self.wave.len() == WAVE_KEPT {
            let mut oldest = self.next * self.hop - reach;
            if !lowest {
                oldest = oldest.min(2 * self.half - HALVES as isize);
            }
            let needed = oldest - self.first;
            self.first += needed;
            self.wave.drain(..needed as usize);
        }
        self.wave.push(sample);
    }

    fn end(&self) -> isize {
        self.first + self.wave.len() as isize
    }
}

pub(crate) struct Spectrum {
    tones: Vec<Tone>,
    /// Of the longest filter, on each side.
    reach: usize,
    halve: [f32; HALVES + 1],
    octaves: [Octave; OCTAVES],
    open: Vec<[f32; BINS]>,
}

impl Spectrum {
    pub fn new(hop: usize) -> Self {
        let tones: Vec<Tone> = (0..IN_OCTAVE).map(Tone::new).collect();
        let reach = tones.iter().map(|tone| tone.even.len()).max().unwrap_or(0);
        let octave = |index| Octave {
            wave: Vec::with_capacity(WAVE_KEPT),
            first: 0,
            hop: (hop >> index) as isize,
            scale: f64::powf(2.0, index as f64 / 2.0) as f32,
            next: 0,
            half: 0,
        };
        let mut spectrum = Self {
            tones,
            reach,
            halve: halving(),
            octaves: std::array::from_fn(octave),
            open: vec![[0.0; BINS]; FRAMES_OPEN],
        };
        spectrum.reset();
        spectrum
    }

    /// Begins with silence before the first sample.
    pub fn reset(&mut self) {
        for octave in &mut self.octaves {
            octave.wave.clear();
            octave.wave.resize(self.reach, 0.0);
            (octave.first, octave.next, octave.half) = (-(self.reach as isize), 0, 0);
        }
    }

    /// Takes one sample, and returns the frame that it completes.
    pub fn hear(&mut self, mut sample: f32) -> Option<&[f32; BINS]> {
        let reach = self.reach as isize;
        for (index, octave) in self.octaves.iter_mut().enumerate() {
            let lowest = index == OCTAVES - 1;
            octave.add(sample, reach, lowest);
            let end = octave.end();
            if octave.next * octave.hop + reach < end {
                let slot = octave.next as usize % FRAMES_OPEN;
                let out = &mut self.open[slot][(OCTAVES - 1 - index) * IN_OCTAVE..][..IN_OCTAVE];
                measure(&self.tones, self.reach, octave, out);
                octave.next += 1;
                if lowest {
                    return Some(&self.open[slot]);
                }
            }
            if lowest || 2 * octave.half + HALVES as isize >= end {
                return None;
            }
            sample = halved(&self.halve, octave);
            octave.half += 1;
        }
        None
    }
}

/// The low-pass filter before every second sample goes, from its middle on.
fn halving() -> [f32; HALVES + 1] {
    let low: [f64; HALVES + 1] = std::array::from_fn(|at| {
        let window = 0.5 + 0.5 * (PI * at as f64 / (HALVES + 1) as f64).cos();
        let x = 0.44 * at as f64;
        if at == 0 {
            window
        } else {
            window * ((PI * x).sin() / (PI * x))
        }
    });
    let sum = low[1..]
        .iter()
        .fold(low[0], |sum, value| sum + value + value);
    low.map(|value| (value / sum) as f32)
}

fn measure(tones: &[Tone], reach: usize, octave: &Octave, out: &mut [f32]) {
    let at = (octave.next * octave.hop - octave.first) as usize;
    let middle = octave.wave[at];
    // Both sides are folded once for all filters.
    let (mut together, mut apart) = ([0.0f32; WAVE_KEPT / 2], [0.0f32; WAVE_KEPT / 2]);
    let (before, after) = (
        &octave.wave[at - reach..at],
        &octave.wave[at + 1..][..reach],
    );
    for (i, (&value, &other)) in after.iter().zip(before.iter().rev()).enumerate() {
        together[i] = value + other;
        apart[i] = value - other;
    }
    for (out, tone) in out.iter_mut().zip(tones) {
        let even = tone.middle * middle + dot(&tone.even, &together[..tone.even.len()]);
        let odd = dot(&tone.odd, &apart[..tone.odd.len()]);
        *out = octave.scale * (even * even + odd * odd).sqrt();
    }
}

fn halved(halve: &[f32; HALVES + 1], octave: &Octave) -> f32 {
    let at = (2 * octave.half - octave.first) as usize;
    let (before, after) = (
        &octave.wave[at - HALVES..at],
        &octave.wave[at + 1..][..HALVES],
    );
    let sides = halve[1..].iter().zip(after).zip(before.iter().rev());
    sides.fold(
        halve[0] * octave.wave[at],
        |sum, ((weight, after), before)| sum + weight * (after + before),
    )
}
