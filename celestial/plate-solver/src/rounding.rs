//! Rounds the numbers of an answer.

/// Rounds a number to a count of decimal places, so an answer has no
/// digits that mean nothing.
pub fn rounded(value: f64, places: i32) -> f64 {
    let scale = libm::pow(10.0, f64::from(places));
    let rounded = libm::round(value * scale) / scale;
    // JSON writes -0 as "-0.0".
    if rounded == 0.0 { 0.0 } else { rounded }
}

/// Rounds a number to a count of digits, for one that can have any size.
pub fn significant(value: f64, digits: i32) -> f64 {
    if value == 0.0 || !value.is_finite() {
        return value;
    }
    let size = libm::floor(libm::log10(value.abs())) as i32;
    rounded(value, digits - 1 - size)
}
