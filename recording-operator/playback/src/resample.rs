//! Converts audio from one sample rate to another.
//!
//! Each call converts a stretch from scratch, so there is no state that could
//! drift: sample `k` of the output is at exactly `k * from / to` of the
//! input. The filter is symmetric, so it delays nothing. A part can then be
//! subtracted from the song that it came from.

/// The zero crossings of the filter on each side of a sample.
const CROSSINGS: f64 = 64.0;

/// How much of the lower rate's band goes through. The rest is the slope of
/// the filter.
const BAND: f64 = 0.96;

/// The shape of the Kaiser window, for about 100 dB of attenuation.
const BETA: f64 = 10.0;

pub struct Resampler {
    /// The input advances by `step / phases` samples for each output sample.
    phases: usize,
    step: usize,
    half: usize,
    /// `2 * half` weights for each phase.
    weights: Vec<f32>,
}

impl Resampler {
    pub fn new(from: u32, to: u32) -> Self {
        let divisor = gcd(from, to);
        let (phases, step) = ((to / divisor) as usize, (from / divisor) as usize);
        // The cutoff in cycles for each input sample, doubled.
        let cutoff = (f64::from(to) / f64::from(from)).min(1.0) * BAND;
        let half = (CROSSINGS / cutoff).ceil() as usize;
        let mut weights = Vec::with_capacity(phases * 2 * half);
        for phase in 0..phases {
            let offset = phase as f64 / phases as f64;
            let row: Vec<f64> = (0..2 * half)
                .map(|tap| {
                    let distance = tap as f64 - (half - 1) as f64 - offset;
                    cutoff * sinc(cutoff * distance) * kaiser(distance / half as f64)
                })
                .collect();
            // Every phase passes a constant unchanged.
            let sum: f64 = row.iter().sum();
            weights.extend(row.iter().map(|weight| (weight / sum) as f32));
        }
        Self {
            phases,
            step,
            half,
            weights,
        }
    }

    /// After how many samples of the output, and of the input, the two begin
    /// at the same moment again.
    pub fn period(&self) -> (usize, usize) {
        (self.phases, self.step)
    }

    /// The input samples on each side that an output sample needs.
    pub fn reach(&self) -> usize {
        self.half
    }

    /// Fills `output` with the samples from `first` on. Outside of `input`,
    /// there is silence.
    pub fn run(&self, input: &[f32], first: usize, output: &mut [f32]) {
        if self.phases == self.step {
            for (index, sample) in output.iter_mut().enumerate() {
                *sample = input.get(first + index).copied().unwrap_or(0.0);
            }
            return;
        }
        let taps = 2 * self.half;
        for (index, sample) in output.iter_mut().enumerate() {
            let position = (first + index) * self.step;
            let (whole, phase) = (position / self.phases, position % self.phases);
            let weights = &self.weights[phase * taps..][..taps];
            // The first input sample under the filter is
            // `whole - (half - 1)`, which can be before the input.
            *sample = match (whole + 1).checked_sub(self.half) {
                Some(start) if start + taps <= input.len() => dot(&input[start..][..taps], weights),
                _ => weights
                    .iter()
                    .enumerate()
                    .filter_map(|(tap, weight)| {
                        let at = (whole + 1 + tap).checked_sub(self.half)?;
                        Some(input.get(at)? * weight)
                    })
                    .sum(),
            };
        }
    }
}

/// The sum of the products. Eight sums side by side let the compiler use
/// vector instructions, which it may not do for one sum of floats.
fn dot(samples: &[f32], weights: &[f32]) -> f32 {
    let (samples, last_samples) = samples.as_chunks::<8>();
    let (weights, last_weights) = weights.as_chunks::<8>();
    let mut sums = [0.0f32; 8];
    for (samples, weights) in samples.iter().zip(weights) {
        for ((sum, sample), weight) in sums.iter_mut().zip(samples).zip(weights) {
            *sum += sample * weight;
        }
    }
    let last: f32 = last_samples
        .iter()
        .zip(last_weights)
        .map(|(sample, weight)| sample * weight)
        .sum();
    sums.iter().sum::<f32>() + last
}

fn gcd(a: u32, b: u32) -> u32 {
    if b == 0 { a } else { gcd(b, a % b) }
}

fn sinc(x: f64) -> f64 {
    let x = x * std::f64::consts::PI;
    if x == 0.0 { 1.0 } else { x.sin() / x }
}

fn kaiser(x: f64) -> f64 {
    if x.abs() > 1.0 {
        return 0.0;
    }
    bessel(BETA * (1.0 - x * x).sqrt()) / bessel(BETA)
}

/// The modified Bessel function of the first kind, of order zero.
fn bessel(x: f64) -> f64 {
    let (mut sum, mut term) = (1.0, 1.0);
    for k in 1..60 {
        let factor = x / 2.0 / f64::from(k);
        term *= factor * factor;
        sum += term;
    }
    sum
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tone(rate: u32, hertz: f64, frames: usize) -> Vec<f32> {
        let turn = std::f64::consts::TAU * hertz / f64::from(rate);
        (0..frames)
            .map(|k| (turn * k as f64).sin() as f32)
            .collect()
    }

    /// The largest difference, without the edges, where the filter sees the
    /// silence around the input.
    fn difference(got: &[f32], want: &[f32], edge: usize) -> f32 {
        got.iter()
            .zip(want)
            .skip(edge)
            .take(got.len() - 2 * edge)
            .map(|(got, want)| (got - want).abs())
            .fold(0.0, f32::max)
    }

    #[test]
    fn a_tone_stays_the_same_tone_at_another_rate() {
        for (from, to) in [
            (48_000, 44_100),
            (44_100, 48_000),
            (96_000, 44_100),
            (44_100, 96_000),
        ] {
            for hertz in [100.0, 5_000.0, 19_000.0] {
                let input = tone(from, hertz, from as usize / 10);
                let mut output = vec![0.0; to as usize / 10];
                Resampler::new(from, to).run(&input, 0, &mut output);
                let error = difference(&output, &tone(to, hertz, output.len()), 200);
                assert!(
                    error < 2e-4,
                    "{from} to {to} at {hertz} Hz is off by {error}"
                );
            }
        }
    }

    #[test]
    fn what_the_lower_rate_can_not_have_is_removed() {
        let input = tone(48_000, 23_000.0, 4_800);
        let mut output = vec![0.0; 4_410];
        Resampler::new(48_000, 44_100).run(&input, 0, &mut output);
        let silence = vec![0.0; output.len()];
        assert!(difference(&output, &silence, 200) < 1e-4);
    }

    #[test]
    fn a_piece_from_the_middle_is_the_same_as_the_whole() {
        let input = tone(44_100, 440.0, 4_410);
        let resampler = Resampler::new(44_100, 48_000);
        let mut whole = vec![0.0; 4_800];
        resampler.run(&input, 0, &mut whole);
        let mut piece = vec![0.0; 1_000];
        resampler.run(&input, 3_000, &mut piece);
        assert_eq!(piece, whole[3_000..4_000]);
    }

    #[test]
    fn the_same_rate_changes_nothing() {
        let mut output = [9.0; 4];
        Resampler::new(44_100, 44_100).run(&[1.0, 2.0, 3.0], 1, &mut output);
        assert_eq!(output, [2.0, 3.0, 0.0, 0.0]);
    }
}
