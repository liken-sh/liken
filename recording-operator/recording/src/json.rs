//! How the types read and write JSON.

use serde::Serializer;
use serde_json::{Map, Value};

/// The fields of an object that its type doesn't know.
pub type Unknown = Map<String, Value>;

/// Says whether a field is left out.
pub(crate) fn is_zero<T: Default + PartialEq>(value: &T) -> bool {
    *value == T::default()
}

/// Writes a number as Go does, so 100 beats a minute are `100` and not `100.0`.
#[expect(
    clippy::cast_possible_truncation,
    reason = "a number above 2^53 has no fraction to lose, and is written as it is"
)]
pub fn number<S: Serializer>(value: &f64, serializer: S) -> Result<S::Ok, S::Error> {
    const EXACT: f64 = 9_007_199_254_740_992.0;
    if value.fract() == 0.0 && value.abs() < EXACT {
        return serializer.serialize_i64(*value as i64);
    }
    serializer.serialize_f64(*value)
}
