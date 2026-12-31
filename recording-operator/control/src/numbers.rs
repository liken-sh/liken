//! Numbers that are whole on one side and not on the other. Two programs that count the
//! same frames have to round in the same way.
#![expect(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    reason = "no session has 2^53 frames"
)]

use crate::time::Span;

pub fn real(number: i64) -> f64 {
    number as f64
}

/// Rounds, and a half to the even number.
pub fn even(number: f64) -> i64 {
    number.round_ties_even() as i64
}

/// Rounds, and a half away from zero.
pub fn nearest(number: f64) -> i64 {
    number.round() as i64
}

/// Cuts off the fraction.
pub fn whole(number: f64) -> i64 {
    number as i64
}

/// How many frames a time has.
pub fn frames_in(time: Span, rate: i64) -> i64 {
    nearest(time.as_seconds() * real(rate))
}

/// Writes a number as people do, so 100 beats are `100`.
pub fn written(number: f64) -> String {
    // The shortest text that reads as the same number, and never an exponent.
    format!("{number}")
}
