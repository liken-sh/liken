//! A stretch of sound becomes numbers for thirds of a semitone, at 440 Hz, without the color of the
//! instrument.

use std::f64::consts::PI;
use std::ops::Range;

use super::fourier::{Complex, Fourier, newest};

/// The rate at which the ear works, in samples a second. The highest note that it fits, with some
/// overtones, is below half of it.
pub(super) const EAR_RATE: usize = 12000;

/// How many samples lie between two frames, a tenth of a second.
pub(super) const HOP: usize = EAR_RATE / 10;

// A low note needs a long window, so that its neighbor is another place in the spectrum. The others
// get a short one, because the chord before must not be in it.
pub(super) const LONG_WINDOW: usize = 4096;
pub(super) const SHORT_WINDOW: usize = 2048;

// The spectrum has thirds of a semitone from LOWEST_BIN on, as MIDI notes. The bins below
// SPLIT_NOTE come from the long window.
pub(super) const LOWEST_NOTE: usize = 28;
pub(super) const NOTES: usize = 72;
const LOWEST_BIN: usize = LOWEST_NOTE - 1;
const PER_SEMITONE: usize = 3;
pub(super) const BINS: usize = (NOTES + 1 + 12) * PER_SEMITONE;
const SPLIT_NOTE: usize = 45;
pub(super) const SPLIT_BIN: usize = (SPLIT_NOTE - LOWEST_BIN) * PER_SEMITONE;

/// How many numbers describe a frame: twelve notes above, and twelve in the bass.
pub(super) const NOTES_HEARD: usize = 24;

// The tuning comes from the bins between these notes.
const TUNED_FROM: usize = (45 - LOWEST_BIN) * PER_SEMITONE;
const TUNED_TO: usize = (88 - LOWEST_BIN) * PER_SEMITONE;

/// How much of the tuning stays from one frame to the next, about 20 s.
const TUNING_MEMORY: f64 = 1.0 - 1.0 / 200.0;

/// Holds the tuning at 440 Hz at first, as so many clear frames would.
const TUNING_DOUBT: f64 = 4.5;

pub(super) type Spectrum = [f64; BINS];

pub(super) fn bin_note(bin: usize) -> f64 {
    LOWEST_BIN as f64 + bin as f64 / PER_SEMITONE as f64
}

/// The shape of a stretch of sound, which begins and ends softly.
pub(super) fn hann(size: usize, at: usize) -> f64 {
    0.5 - 0.5 * (2.0 * PI * at as f64 / (size - 1) as f64).cos()
}

/// A stretch of sound with what brings it to the bins.
pub(super) struct Window {
    fourier: Fourier,
    pub shape: Vec<f64>,
    /// The first line of the spectrum that a bin has, and how much each counts.
    weights: Vec<(usize, Vec<f64>)>,
    power: Vec<f64>,
}

impl Window {
    pub fn new(size: usize) -> Self {
        let shape: Vec<f64> = (0..size).map(|at| hann(size, at)).collect();
        let sum: f64 = shape.iter().sum();
        Self {
            fourier: Fourier::new(size),
            shape: shape.iter().map(|value| value / sum).collect(),
            weights: (0..BINS).map(|bin| weights(size, bin)).collect(),
            power: vec![0.0; size / 2 + 1],
        }
    }

    /// Writes the magnitudes of some bins. The sound ends at `end` in a ring.
    pub fn measure(&mut self, ring: &[f32], end: usize, out: &mut Spectrum, bins: Range<usize>) {
        let shape = std::mem::take(&mut self.shape);
        self.measure_with(&shape, ring, end, out, bins);
        self.shape = shape;
    }

    /// The same with another shape, which can be shorter than the window.
    pub fn measure_with(
        &mut self,
        shape: &[f64],
        ring: &[f32],
        end: usize,
        out: &mut Spectrum,
        bins: Range<usize>,
    ) {
        let data = &mut self.fourier.data;
        for ((data, sample), shape) in data
            .iter_mut()
            .zip(newest(ring, end, shape.len()))
            .zip(shape)
        {
            *data = Complex {
                re: f64::from(*sample) * shape,
                im: 0.0,
            };
        }
        data[shape.len()..].fill(Complex::default());
        self.fourier.run();
        for (power, value) in self.power.iter_mut().zip(&self.fourier.data) {
            *power = value.length();
        }
        for (out, (from, weights)) in out[bins.clone()].iter_mut().zip(&self.weights[bins]) {
            *out = weights
                .iter()
                .zip(&self.power[*from..])
                .fold(0.0, |sum, (weight, power)| sum + weight * power);
        }
    }
}

/// Returns the first line of a bin, and how much this line and the next ones count.
fn weights(size: usize, bin: usize) -> (usize, Vec<f64>) {
    let width = EAR_RATE as f64 / size as f64;
    let note = bin_note(bin);
    let hertz = 440.0 * f64::powf(2.0, (note - 69.0) / 12.0);
    // A bin is at least as wide as the lines of the spectrum are apart.
    let reach = (1.0 / PER_SEMITONE as f64).max(12.0 * (1.0 + width / hertz).log2());
    let mut first = 0;
    let mut weights = Vec::new();
    for line in 0..=size / 2 {
        let distance =
            (69.0 + 12.0 * ((line as f64 * width).max(1.0) / 440.0).log2() - note).abs() / reach;
        if distance >= 1.0 {
            continue;
        }
        if weights.is_empty() {
            first = line;
        }
        weights.push(0.5 + 0.5 * (PI * distance).cos());
    }
    let total: f64 = weights.iter().sum();
    (
        first,
        weights
            .iter()
            .map(|value| value / total.max(1e-9))
            .collect(),
    )
}

/// How far the music is from 440 Hz, in semitones. Old recordings are often a third of a semitone
/// off.
pub(super) struct Tuning {
    turns: Vec<Complex>,
    sum: Complex,
    loudest: f64,
}

impl Tuning {
    pub fn new() -> Self {
        let turns = (0..BINS)
            .map(|bin| Complex::turned(2.0 * PI * bin_note(bin)))
            .collect();
        Self {
            turns,
            sum: Complex::default(),
            loudest: 0.0,
        }
    }

    pub fn reset(&mut self) {
        (self.sum, self.loudest) = (Complex::default(), 0.0);
    }

    /// Takes the peaks of a frame and returns the tuning of the last seconds.
    pub fn hear(&mut self, spectrum: &Spectrum) -> f64 {
        let peak = |i: usize| {
            i > TUNED_FROM
                && i < TUNED_TO - 1
                && spectrum[i] > spectrum[i - 1]
                && spectrum[i] >= spectrum[i + 1]
        };
        let mut sum = Complex::default();
        let mut energy = 1e-9;
        for i in TUNED_FROM..TUNED_TO {
            if peak(i) || peak(i - 1) || peak(i + 1) {
                sum += self.turns[i] * spectrum[i];
                energy += spectrum[i];
            }
        }
        self.loudest = self.loudest.max(energy);
        self.sum *= TUNING_MEMORY;
        if energy > self.loudest * 1e-3 + 1e-7 {
            self.sum += sum * (1.0 / energy);
        }
        self.now()
    }

    pub fn now(&self) -> f64 {
        self.sum.im.atan2(self.sum.re + TUNING_DOUBT) / (2.0 * PI)
    }
}

/// Moves a spectrum to 440 Hz.
pub(super) fn retune(spectrum: &Spectrum, semitones: f64) -> Spectrum {
    let thirds = semitones * PER_SEMITONE as f64;
    let whole = thirds.floor();
    let rest = thirds - whole;
    std::array::from_fn(|i| {
        let low = (i as isize + whole as isize).clamp(0, BINS as isize - 1) as usize;
        spectrum[low] * (1.0 - rest) + spectrum[(low + 1).min(BINS - 1)] * rest
    })
}

/// Keeps what stands out from its neighborhood of an octave. So the color of an instrument and the
/// loudness count less.
pub(super) fn whiten(spectrum: &Spectrum) -> Spectrum {
    let mean = neighborhood(spectrum);
    let spread = std::array::from_fn(|i| (spectrum[i] - mean[i]) * (spectrum[i] - mean[i]));
    let variance = neighborhood(&spread);
    std::array::from_fn(|i| {
        let above = spectrum[i] - mean[i];
        if above > 0.0 {
            above / (variance[i].max(1e-14).sqrt() + 1e-6).powf(0.7)
        } else {
            0.0
        }
    })
}

/// The average of the bins up to half an octave away on both sides.
fn neighborhood(of: &Spectrum) -> Spectrum {
    const REACH: isize = 6 * PER_SEMITONE as isize;
    let at = |i: isize| of[i.clamp(0, BINS as isize - 1) as usize];
    let mut sum: f64 = (-REACH..=REACH).map(at).sum();
    std::array::from_fn(|i| {
        let average = sum / (2 * REACH + 1) as f64;
        let i = i as isize;
        sum += at(i + REACH + 1) - at(i - REACH);
        average
    })
}
