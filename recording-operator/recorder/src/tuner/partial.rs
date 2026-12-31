//! One partial of a sound, measured by the phase that it has at two moments.

use std::f64::consts::PI;

/// How a partial is measured: with two Hann windows that start [`far`](Self::far) samples
/// apart, and a third one that says how many turns the phase made between them.
pub struct Look {
    pub length: usize,
    near: usize,
    far: usize,
    /// What each of the three windows takes of each sample.
    weights: Vec<[f64; 3]>,
}

/// One frequency of a sound. Its strength is only comparable with another one of the same
/// look.
#[derive(Clone, Copy, Debug, Default)]
pub struct Partial {
    pub hertz: f64,
    pub strength: f64,
}

impl Partial {
    /// Whether the partial is the one that was expected. A place between two partials has the
    /// frequency of the stronger one.
    pub fn is_near(&self, expected: f64, share: f64) -> bool {
        (self.hertz - expected).abs() < share * expected
    }
}

/// A complex number.
#[derive(Clone, Copy, Default)]
struct Turn(f64, f64);

impl Turn {
    fn add(&mut self, x: f64, y: f64) {
        self.0 += x;
        self.1 += y;
    }

    fn times(self, other: Self) -> Self {
        Self(
            self.0 * other.0 - self.1 * other.1,
            self.0 * other.1 + self.1 * other.0,
        )
    }

    /// The angle from `earlier` to this one.
    fn since(self, earlier: Self) -> f64 {
        let Self(x, y) = self.times(Self(earlier.0, -earlier.1));
        y.atan2(x)
    }

    fn length(self) -> f64 {
        self.0.hypot(self.1)
    }
}

impl Look {
    pub fn new(length: usize) -> Self {
        let (near, far) = (length / 12, length / 3);
        let mut weights = vec![[0.0; 3]; length + far];
        for index in 0..length {
            let weight = 0.5 - 0.5 * (2.0 * PI * (index as f64 + 0.5) / length as f64).cos();
            weights[index][0] = weight;
            weights[index + near][1] = weight;
            weights[index + far][2] = weight;
        }
        Self {
            length,
            near,
            far,
            weights,
        }
    }

    /// Measures the newest sound around a frequency.
    pub fn partial(&self, sound: &[f64], rate: f64, hertz: f64) -> Partial {
        let (sine, cosine) = (-2.0 * PI * hertz / rate).sin_cos();
        let turn = Turn(cosine, sine);
        let (mut first, mut near, mut far) = (Turn::default(), Turn::default(), Turn::default());
        let mut angle = Turn(1.0, 0.0);
        let newest = &sound[sound.len() - self.weights.len()..];
        for (sample, weights) in newest.iter().zip(&self.weights) {
            let (x, y) = (angle.0 * sample, angle.1 * sample);
            first.add(x * weights[0], y * weights[0]);
            near.add(x * weights[1], y * weights[1]);
            far.add(x * weights[2], y * weights[2]);
            angle = angle.times(turn);
        }
        let coarse = near.since(first) / self.near as f64;
        let fine = far.since(first) / self.far as f64;
        let whole = 2.0 * PI / self.far as f64;
        let fine = fine + whole * ((coarse - fine) / whole).round();
        Partial {
            hertz: hertz + fine * rate / (2.0 * PI),
            strength: first.length() + far.length(),
        }
    }
}
