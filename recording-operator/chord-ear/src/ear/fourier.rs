//! A Fourier transform in place, for sizes that are powers of 2.

use std::f64::consts::PI;
use std::ops::{Add, AddAssign, Mul, MulAssign, Sub};

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(super) struct Complex {
    pub re: f64,
    pub im: f64,
}

impl Complex {
    /// A number on the unit circle.
    pub fn turned(by: f64) -> Self {
        Self {
            re: by.cos(),
            im: by.sin(),
        }
    }

    pub fn length(self) -> f64 {
        (self.re * self.re + self.im * self.im).sqrt()
    }
}

impl Add for Complex {
    type Output = Self;

    fn add(self, other: Self) -> Self {
        Self {
            re: self.re + other.re,
            im: self.im + other.im,
        }
    }
}

impl AddAssign for Complex {
    fn add_assign(&mut self, other: Self) {
        *self = *self + other;
    }
}

impl Sub for Complex {
    type Output = Self;

    fn sub(self, other: Self) -> Self {
        Self {
            re: self.re - other.re,
            im: self.im - other.im,
        }
    }
}

impl Mul for Complex {
    type Output = Self;

    fn mul(self, other: Self) -> Self {
        Self {
            re: self.re * other.re - self.im * other.im,
            im: self.re * other.im + self.im * other.re,
        }
    }
}

impl Mul<f64> for Complex {
    type Output = Self;

    fn mul(self, by: f64) -> Self {
        Self {
            re: self.re * by,
            im: self.im * by,
        }
    }
}

impl MulAssign<f64> for Complex {
    fn mul_assign(&mut self, by: f64) {
        *self = *self * by;
    }
}

pub(super) struct Fourier {
    pub data: Vec<Complex>,
    /// The turns of each round, one round after the other, so that a round reads them in order.
    turns: Vec<Vec<Complex>>,
    swap: Vec<(usize, usize)>,
}

impl Fourier {
    pub fn new(size: usize) -> Self {
        let turn = |at: usize| Complex::turned(-2.0 * PI * at as f64 / size as f64);
        let round = |half: usize| (0..half).map(|i| turn(i * (size / (2 * half)))).collect();
        let bits = size.trailing_zeros();
        let turned = |i: usize| i.reverse_bits() >> (usize::BITS - bits);
        Self {
            data: vec![Complex::default(); size],
            turns: (0..bits).map(|bit| round(1 << bit)).collect(),
            swap: (0..size)
                .map(|i| (i, turned(i)))
                .filter(|(i, j)| i < j)
                .collect(),
        }
    }

    /// Transforms the data.
    pub fn run(&mut self) {
        for &(i, j) in &self.swap {
            self.data.swap(i, j);
        }
        for turns in &self.turns {
            let half = turns.len();
            for block in self.data.chunks_exact_mut(2 * half) {
                let (low, high) = block.split_at_mut(half);
                for ((low, high), &turn) in low.iter_mut().zip(high).zip(turns) {
                    let (a, b) = (*low, *high * turn);
                    (*low, *high) = (a + b, a - b);
                }
            }
        }
    }
}

/// Returns the last samples of a ring whose next place is `end`, as two pieces.
pub(super) fn newest(ring: &[f32], end: usize, size: usize) -> impl Iterator<Item = &f32> {
    let (after, before) = if end >= size {
        (&ring[end - size..end], &ring[..0])
    } else {
        (&ring[ring.len() + end - size..], &ring[..end])
    };
    after.iter().chain(before)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_tone_is_one_line() {
        let mut fourier = Fourier::new(64);
        for (i, value) in fourier.data.iter_mut().enumerate() {
            *value = Complex {
                re: (2.0 * PI * 5.0 * i as f64 / 64.0).cos(),
                im: 0.0,
            };
        }
        fourier.run();
        for (line, value) in fourier.data.iter().enumerate() {
            let want = if line == 5 || line == 59 { 32.0 } else { 0.0 };
            assert!(
                (value.length() - want).abs() < 1e-9,
                "line {line} is {value:?}"
            );
        }
    }

    #[test]
    fn a_ring_ends_at_its_next_place() {
        let ring = [4.0, 5.0, 1.0, 2.0, 3.0];
        let read = |end, size| newest(&ring, end, size).copied().collect::<Vec<_>>();
        assert_eq!(read(2, 4), [2.0, 3.0, 4.0, 5.0]);
        assert_eq!(read(4, 2), [1.0, 2.0]);
        assert_eq!(read(0, 3), [1.0, 2.0, 3.0]);
    }
}
