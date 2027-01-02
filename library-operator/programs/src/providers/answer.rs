//! How the fields of an answer are read.

use serde::{Deserialize, Deserializer};

/// Reads a field that the provider can leave out or write as `null`, which mean the same.
pub(super) fn or_default<'de, D: Deserializer<'de>, T: Deserialize<'de> + Default>(
    from: D,
) -> Result<T, D::Error> {
    Option::deserialize(from).map(Option::unwrap_or_default)
}

/// A name of a provider's list.
#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Named {
    #[serde(deserialize_with = "or_default")]
    pub name: String,
}

pub(super) fn names_of(held: &[Named]) -> Vec<String> {
    held.iter()
        .map(|one| one.name.trim())
        .filter(|name| !name.is_empty())
        .map(str::to_owned)
        .collect()
}
