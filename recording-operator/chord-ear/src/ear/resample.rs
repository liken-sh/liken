//! Brings sound to another rate, and delays it by about a millisecond.

use std::f64::consts::PI;

/// How many zero crossings of the low-pass filter lie on each side of its middle.
const ZEROS: f64 = 12.0;

/// After each sample that comes in, [`Resampler::pull`] gives those that follow from it.
pub(super) struct Resampler {
    up: usize,
    down: usize,
    /// The filter as rows, one for each of the `up` places between two samples that come in. The
    /// first number of a row is for the newest sample. It's empty when both rates are the same.
    rows: Vec<Vec<f32>>,
    /// The last samples twice, one after the other, so that the last ones are always a slice. The
    /// newest is at `next`, and the older ones after it.
    past: Vec<f32>,
    next: usize,
    phase: usize,
}

impl Resampler {
    pub fn new(rate: usize, to: usize) -> Self {
        let divisor = greatest_divisor(rate, to);
        let (up, down) = (to / divisor, rate / divisor);
        if up == down {
            return Self {
                up,
                down,
                rows: Vec::new(),
                past: vec![0.0],
                next: 0,
                phase: up,
            };
        }
        // The filter ends at 0.46 of the lower one of the two rates.
        let step = up.max(down) as f64 / 0.92;
        let half = (ZEROS * step).ceil();
        let width = (2 * half as usize + up) / up + 1;
        let tap = |at: usize| {
            let x = at as f64 - half;
            if x.abs() >= half {
                return 0.0;
            }
            let window = 0.5 + 0.5 * (PI * x / half).cos();
            (sinc(x / step) / step * window * up as f64) as f32
        };
        let rows = (0..up)
            .map(|phase| (0..width).map(|ago| tap(phase + ago * up)).collect())
            .collect();
        Self {
            up,
            down,
            rows,
            past: vec![0.0; 2 * width],
            next: 0,
            phase: up,
        }
    }

    /// Takes one sample. All that follow from the one before have to be gone.
    pub fn push(&mut self, sample: f32) {
        self.phase -= self.up;
        let width = self.past.len() / 2;
        if width == 0 {
            self.past[0] = sample;
            return;
        }
        self.next = if self.next == 0 {
            width - 1
        } else {
            self.next - 1
        };
        self.past[self.next] = sample;
        self.past[self.next + width] = sample;
    }

    pub fn pull(&mut self) -> Option<f32> {
        if self.phase >= self.up {
            return None;
        }
        let sum = match self.rows.get(self.phase) {
            Some(row) => {
                let past = &self.past[self.next..][..row.len()];
                row.iter()
                    .zip(past)
                    .fold(0.0, |sum, (weight, value)| sum + weight * value)
            }
            None => self.past[0],
        };
        self.phase += self.down;
        Some(sum)
    }

    pub fn reset(&mut self) {
        self.past.fill(0.0);
        (self.next, self.phase) = (0, self.up);
    }
}

fn sinc(x: f64) -> f64 {
    if x == 0.0 {
        1.0
    } else {
        (PI * x).sin() / (PI * x)
    }
}

fn greatest_divisor(a: usize, b: usize) -> usize {
    if b == 0 {
        a
    } else {
        greatest_divisor(b, a % b)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Returns the largest value of a tone after it settled, at 12000 samples a second.
    fn loudness(rate: usize, hertz: f64) -> f32 {
        let mut resampler = Resampler::new(rate, 12000);
        let mut out = Vec::new();
        for at in 0..rate {
            resampler.push((2.0 * PI * hertz * at as f64 / rate as f64).sin() as f32);
            while let Some(sample) = resampler.pull() {
                out.push(sample);
            }
        }
        assert_eq!(out.len(), 12000, "a second at {rate}");
        out[2000..]
            .iter()
            .fold(0.0, |most, value| most.max(value.abs()))
    }

    #[test]
    fn a_tone_stays_and_one_that_the_new_rate_cannot_have_goes() {
        for rate in [8000, 11025, 12000, 22050, 44100, 48000, 96000, 192000] {
            let low = loudness(rate, 1000.0);
            assert!((0.98..1.02).contains(&low), "{low} of 1000 Hz at {rate}");
        }
        for rate in [22050, 44100, 48000, 192000] {
            assert!(loudness(rate, 7000.0) < 0.01, "7000 Hz at {rate}");
        }
    }
}
