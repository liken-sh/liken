//! A gain that changes over time, as a function of the frame.
//!
//! The mixdown writes some frames twice, when somebody changes what comes
//! next. So a gain has to have the same value for the same frame each time,
//! and can't be a number that moves on.

use std::collections::VecDeque;

/// The slopes that a curve remembers. The tape isn't long enough for more.
const MOST: usize = 8;

#[derive(Clone, Copy, Debug)]
struct Slope {
    /// The first frame of it.
    start: u64,
    from: f32,
    to: f32,
    length: u32,
}

impl Slope {
    fn at(&self, frame: u64) -> f32 {
        let done = frame.saturating_sub(self.start);
        if done >= u64::from(self.length) {
            self.to
        } else {
            self.from + (self.to - self.from) * done as f32 / self.length as f32
        }
    }
}

#[derive(Clone, Debug)]
pub struct Curve(VecDeque<Slope>);

impl Curve {
    pub fn flat(value: f32) -> Self {
        Self(VecDeque::from([Slope {
            start: 0,
            from: value,
            to: value,
            length: 0,
        }]))
    }

    /// Goes to a value in `length` frames, from the frame `at` on. What was
    /// planned after that frame doesn't count anymore.
    pub fn turn(&mut self, at: u64, to: f32, length: u32) {
        if self.last() == to && self.0.back().is_some_and(|slope| slope.start <= at) {
            return;
        }
        let from = self.at(at);
        while self.0.back().is_some_and(|slope| slope.start >= at) {
            self.0.pop_back();
        }
        self.0.push_back(Slope {
            start: at,
            from,
            to,
            length,
        });
        if self.0.len() > MOST {
            self.0.pop_front();
        }
    }

    pub fn at(&self, frame: u64) -> f32 {
        let slope = self.0.iter().rev().find(|slope| slope.start <= frame);
        match (slope, self.0.front()) {
            (Some(slope), _) => slope.at(frame),
            (None, Some(first)) => first.from,
            (None, None) => 0.0,
        }
    }

    /// The value at the end of the last slope.
    pub fn last(&self) -> f32 {
        self.0.back().map_or(0.0, |slope| slope.to)
    }

    /// The value in the whole stretch, when it doesn't change there.
    pub fn constant(&self, from: u64, to: u64) -> Option<f32> {
        let changes = |slope: &Slope| {
            slope.start < to && slope.start + u64::from(slope.length) > from
                || slope.start > from && slope.start < to
        };
        (!self.0.iter().any(changes)).then(|| self.at(from))
    }

    /// Multiplies each frame's gain with the curve.
    pub fn apply(&self, first: u64, gains: &mut [f32]) {
        match self.constant(first, first + gains.len() as u64) {
            Some(1.0) => {}
            Some(value) => gains.iter_mut().for_each(|gain| *gain *= value),
            None => {
                for (index, gain) in gains.iter_mut().enumerate() {
                    *gain *= self.at(first + index as u64);
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_curve_goes_straight_to_its_next_value() {
        let mut curve = Curve::flat(1.0);
        curve.turn(100, 0.0, 10);
        assert_eq!((curve.at(0), curve.at(100), curve.at(105)), (1.0, 1.0, 0.5));
        assert_eq!((curve.at(110), curve.last()), (0.0, 0.0));
        assert_eq!(curve.constant(0, 100), Some(1.0));
        assert_eq!(curve.constant(90, 101), None);
        assert_eq!(curve.constant(110, 200), Some(0.0));
    }

    #[test]
    fn a_change_in_the_middle_of_a_slope_begins_where_the_slope_is() {
        let mut curve = Curve::flat(1.0);
        curve.turn(100, 0.0, 10);
        curve.turn(105, 1.0, 10);
        assert_eq!((curve.at(104), curve.at(105)), (0.6, 0.5));
        assert_eq!((curve.at(110), curve.at(115)), (0.75, 1.0));
    }

    #[test]
    fn a_change_takes_the_place_of_what_was_planned_after_it() {
        let mut curve = Curve::flat(1.0);
        curve.turn(500, 0.0, 10);
        curve.turn(100, 0.5, 10);
        assert_eq!((curve.at(110), curve.at(600)), (0.5, 0.5));
    }

    #[test]
    fn the_gains_of_a_stretch_are_those_of_its_frames() {
        let mut curve = Curve::flat(0.0);
        curve.turn(2, 1.0, 2);
        let mut gains = [0.5; 6];
        curve.apply(0, &mut gains);
        assert_eq!(gains, [0.0, 0.0, 0.0, 0.25, 0.5, 0.5]);
    }
}
