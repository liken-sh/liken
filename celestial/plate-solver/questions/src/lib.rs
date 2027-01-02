//! The questions of plate-solver, and their answers. Each module has the
//! types of the question with its name, and `client` asks a server.

#[cfg(feature = "client")]
pub mod client;
pub mod ready;
pub mod solve;
pub mod stars;

use serde::{Deserialize, Deserializer};

/// Reads a field that can be null and has to be there. serde takes a field
/// that is missing for a null, and a missing field means that the server is of
/// another version than its client.
fn nullable<'de, D, T>(field: D) -> Result<Option<T>, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de>,
{
    Option::deserialize(field)
}
