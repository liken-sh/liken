//! Finds the level at which the pixels of a frame are saturated.

use std::io;

use crate::fits::{Image, Window};

/// How many of the highest values of a frame are compared.
const HIGHEST: usize = 16;

/// How many rows are in memory at once.
const ROWS: usize = 64;

/// The level at which a pixel is saturated, or infinity when none is.
///
/// `celestial-solver` estimates the level from the pixels that it searches.
/// A tile of faint sky would give a level far below the camera's, so this
/// reads the whole frame.
pub fn level(image: &Image) -> io::Result<f64> {
    let mut highest = Highest::default();
    for top in (0..image.height).step_by(ROWS) {
        let window = Window {
            left: 0,
            top,
            right: image.width,
            bottom: (top + ROWS).min(image.height),
        };
        for value in image.read(window)? {
            highest.add(value);
        }
    }
    Ok(highest.level())
}

/// The highest values, highest first, and how many pixels have each.
#[derive(Default)]
struct Highest(Vec<(f32, usize)>);

impl Highest {
    fn add(&mut self, value: f32) {
        let full = self.0.len() == HIGHEST;
        if !value.is_finite() || full && self.0.last().is_some_and(|(lowest, _)| value < *lowest) {
            return;
        }
        let at = self.0.partition_point(|(other, _)| *other > value);
        match self.0.get_mut(at) {
            Some((other, count)) if *other == value => *count += 1,
            _ => {
                self.0.insert(at, (value, 1));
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
        values.iter().for_each(|value| highest.add(*value));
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
}
