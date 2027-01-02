//! How the fields of an answer are read.

use serde::{Deserialize, Deserializer};

/// Reads a field that the provider can leave out or write as `null`, which mean the same.
pub(super) fn or_default<'de, D: Deserializer<'de>, T: Deserialize<'de> + Default>(
    from: D,
) -> Result<T, D::Error> {
    Option::deserialize(from).map(Option::unwrap_or_default)
}
