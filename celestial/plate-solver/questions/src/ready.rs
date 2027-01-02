//! `GET /ready`: what a server answers from. A server that listens is ready.

use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Answer {
    /// Whether the server has a directory of frames. Without one it refuses
    /// every question `stars`.
    pub frames: bool,
    /// Null for a server without a catalog, which refuses every `solve`.
    #[serde(deserialize_with = "crate::nullable")]
    pub catalog: Option<Catalog>,
}

/// What a catalog has in it, from the header of its file.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Catalog {
    /// The release of Gaia that the stars come from, such as `DR4`, or
    /// empty for a catalog of an epoch that no release has.
    pub release: String,
    /// The year for which the catalog lists the stars' positions.
    pub epoch: f64,
    /// Every star of the catalog is at least this bright.
    pub limiting_magnitude: f64,
    pub stars: u64,
}
