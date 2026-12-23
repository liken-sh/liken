//! Finds the level at which the pixels of a frame are saturated.

use std::io;
use std::sync::{Mutex, MutexGuard, PoisonError};

use rayon::prelude::*;

use crate::fits::{Image, Window};

/// How many of the highest values of a frame are compared.
const HIGHEST: usize = 16;

/// How many rows are in memory at once.
const ROWS: usize = 16;

/// How many values are compared at once with the lowest of the highest.
const BLOCK: usize = 64;

/// The level at which a pixel is saturated, or infinity when none is.
///
/// `celestial-solver` estimates the level from the pixels that it searches.
/// A tile of faint sky would give a level far below the camera's, so this
/// reads the whole frame.
pub fn level(image: &Image) -> io::Result<f64> {
    let tops: Vec<usize> = (0..image.height).step_by(ROWS).collect();
    let highest = Mutex::new(Highest::default());
    tops.par_iter().try_for_each_init(Vec::new, |values, top| {
        let window = Window {
            left: 0,
            top: *top,
            right: image.width,
            bottom: (top + ROWS).min(image.height),
        };
        image.read(window, values)?;
        // The other rows tell how bright a value must be to count. Without
        // that, rows of plain sky would compare each of their pixels.
        let lowest = lock(&highest).lowest();
        let mut here = Highest::default();
        for block in values.chunks(BLOCK) {
            here.add_block(block, lowest);
        }
        lock(&highest).merge(here);
        Ok::<_, io::Error>(())
    })?;
    Ok(highest
        .into_inner()
        .unwrap_or_else(PoisonError::into_inner)
        .level())
}

/// No code panics with the lock, so the list is whole in any case.
fn lock(highest: &Mutex<Highest>) -> MutexGuard<'_, Highest> {
    highest.lock().unwrap_or_else(PoisonError::into_inner)
}

/// The highest values, highest first, and how many pixels have each.
#[derive(Default)]
struct Highest(Vec<(f32, usize)>);

impl Highest {
    /// The lowest value of a full list. A value below it is not one of the
    /// highest.
    fn lowest(&self) -> f32 {
        let full = self.0.len() == HIGHEST;
        let lowest = self.0.last().filter(|_| full);
        lowest.map_or(f32::NEG_INFINITY, |(lowest, _)| *lowest)
    }

    /// Adds the values of a block, unless all of them are below `lowest` or
    /// the lowest of this list. That is so for most blocks, and quick to
    /// tell.
    fn add_block(&mut self, values: &[f32], lowest: f32) {
        let mut largest = [f32::NEG_INFINITY; 8];
        for values in values.chunks(8) {
            for (a, b) in largest.iter_mut().zip(values) {
                *a = if b > a { *b } else { *a };
            }
        }
        let largest = largest.into_iter().fold(f32::NEG_INFINITY, f32::max);
        if largest < lowest.max(self.lowest()) {
            return;
        }
        for value in values {
            self.add(*value, 1);
        }
    }

    /// Adds the highest values of another part of the frame. A value that is
    /// one of the highest of the frame is one of the highest of each part
    /// that has it.
    fn merge(&mut self, other: Self) {
        for (value, count) in other.0 {
            self.add(value, count);
        }
    }

    fn add(&mut self, value: f32, times: usize) {
        let full = self.0.len() == HIGHEST;
        if !value.is_finite() || full && self.0.last().is_some_and(|(lowest, _)| value < *lowest) {
            return;
        }
        let at = self.0.partition_point(|(other, _)| *other > value);
        match self.0.get_mut(at) {
            Some((other, count)) if *other == value => *count += times,
            _ => {
                self.0.insert(at, (value, times));
                self.0.truncate(HIGHEST);
            }
        }
    }

    /// The highest value of a clipped sensor has the pixels of every
    /// brighter light. So it has more of them than each of the values just
    /// below it. Without that comparison, a value that two pixels of a faint
    /// star share would count as clipped, and no star would have a width.
    fn level(&self) -> f64 {
        match self.0.as_slice() {
            [(value, count), below @ ..]
                if !below.is_empty() && below.iter().all(|(_, other)| other < count) =>
            {
                // A sensor stops being linear a little below its highest value.
                f64::from(*value) * 0.9
            }
            _ => f64::INFINITY,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn level(values: &[f32]) -> f64 {
        let mut highest = Highest::default();
        values.iter().for_each(|value| highest.add(*value, 1));
        highest.level()
    }

    #[test]
    fn a_frame_is_clipped_when_its_highest_value_stands_out() {
        assert_eq!(level(&[1.0, 100.0, 7.0, 100.0, f32::NAN]), 90.0);
        assert_eq!(level(&[1.0, 100.0, 99.0, 100.0, 99.0]), f64::INFINITY);
        assert_eq!(level(&[1.0, 100.0]), f64::INFINITY);
        assert_eq!(level(&[5.0, 5.0]), f64::INFINITY);
        assert_eq!(level(&[]), f64::INFINITY);
    }

    #[test]
    fn values_far_below_the_highest_do_not_count() {
        let sky = [3.0; 50];
        let bright: Vec<f32> = (100..130).map(|value| value as f32).collect();
        assert_eq!(level(&[&sky[..], &bright, &[129.0]].concat()), 129.0 * 0.9);
    }

    #[test]
    fn the_highest_of_the_parts_are_those_of_the_frame() {
        let values: Vec<f32> = (0..4000).map(|i| (i * 40_503 % 997) as f32).collect();
        let mut whole = Highest::default();
        values.iter().for_each(|value| whole.add(*value, 1));
        let mut merged = Highest::default();
        for part in values.chunks(700) {
            let lowest = merged.lowest();
            let mut here = Highest::default();
            part.chunks(BLOCK)
                .for_each(|block| here.add_block(block, lowest));
            merged.merge(here);
        }
        assert_eq!(merged.0, whole.0);
    }
}
