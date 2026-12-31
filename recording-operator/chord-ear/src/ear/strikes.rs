//! Finds the moments at which somebody strikes strings or keys.

use super::fourier::{Complex, Fourier, newest};
use super::spectrum::{EAR_RATE, hann};

/// The sound in which a strike is looked for.
const WINDOW: usize = 512;

/// How far apart the looks are: a hundredth of a second.
pub(super) const STRIKE_HOP: usize = EAR_RATE / 100;

/// How many lines of the spectrum count, up to 4.7 kHz.
const LINES: usize = 200;

// A strike is where more of the spectrum grows than in the last half second.
const MORE: f64 = 2.0;
const LEAST: f64 = 0.10;
const MEAN: usize = 50;

/// How many looks have to be over until it's known that none grew more.
pub(super) const STRIKE_AFTER: usize = 3;

/// How many looks lie between two strikes at least.
const APART: isize = 6;

/// How much of the loudest line stays from one look to the next, so that the level of an input
/// doesn't matter. It falls by half in 7 s.
const FALLS: f64 = 0.999;

pub(super) struct Strikes {
    fourier: Fourier,
    shape: Vec<f64>,
    /// The last lines, as logarithms, with an empty one at both ends.
    lines: [[f64; LINES + 2]; 3],
    grew: [f64; MEAN],
    looks: usize,
    loudest: f64,
    /// The look of the newest strike.
    last: isize,
}

impl Strikes {
    pub fn new() -> Self {
        Self {
            fourier: Fourier::new(WINDOW),
            shape: (0..WINDOW)
                .map(|at| hann(WINDOW, at) * 4.0 / WINDOW as f64)
                .collect(),
            lines: [[0.0; LINES + 2]; 3],
            grew: [0.0; MEAN],
            looks: 0,
            loudest: 0.0,
            last: -APART,
        }
    }

    pub fn reset(&mut self) {
        (self.looks, self.loudest, self.last) = (0, 0.0, -APART);
        self.lines = [[0.0; LINES + 2]; 3];
        self.grew = [0.0; MEAN];
    }

    /// Looks at the end of the sound in a ring, and says whether there was a strike some looks ago.
    pub fn hear(&mut self, ring: &[f32], end: usize) -> bool {
        for ((data, sample), shape) in self
            .fourier
            .data
            .iter_mut()
            .zip(newest(ring, end, WINDOW))
            .zip(&self.shape)
        {
            *data = Complex {
                re: f64::from(*sample) * shape,
                im: 0.0,
            };
        }
        self.fourier.run();
        let two_ago = self.lines[(self.looks + 1) % 3];
        let now = &mut self.lines[self.looks % 3][1..=LINES];
        self.loudest = (self.loudest * FALLS).max(1e-4);
        for (now, value) in now.iter_mut().zip(&self.fourier.data[1..]) {
            *now = value.length();
            self.loudest = self.loudest.max(*now);
        }
        let mut grew = 0.0;
        for (now, before) in now.iter_mut().zip(two_ago.windows(3)) {
            *now = (*now / self.loudest * 100.0).ln_1p();
            grew += (*now - before[0].max(before[1]).max(before[2])).max(0.0);
        }
        self.grew[self.looks % MEAN] = grew / LINES as f64;
        self.looks += 1;
        self.peak()
    }

    /// How much grew some looks ago.
    fn at(&self, ago: usize) -> f64 {
        self.grew[(self.looks + MEAN - 1 - ago) % MEAN]
    }

    fn peak(&mut self) -> bool {
        let at = self.looks as isize - 1 - STRIKE_AFTER as isize;
        if at < 0 || at - self.last < APART {
            return false;
        }
        let grew = self.at(STRIKE_AFTER);
        if (0..=2 * STRIKE_AFTER).any(|ago| self.at(ago) > grew) {
            return false;
        }
        let mean = self
            .grew
            .iter()
            .fold(0.0, |mean, each| mean + each / MEAN as f64);
        if grew < LEAST + MORE * mean {
            return false;
        }
        self.last = at;
        true
    }
}
