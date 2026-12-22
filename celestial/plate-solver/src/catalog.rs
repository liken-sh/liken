//! The catalog of stars that a solve matches against.

use std::path::Path;

pub use celestial_catalog::query::catalog::Catalog;
use serde::{Deserialize, Serialize};

use crate::failure::Failure;

/// What a catalog has in it, from the header of its file.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Description {
    /// The release of Gaia that the stars come from, such as `DR4`, or
    /// empty for a catalog of an epoch that no release has.
    pub release: String,
    /// The year for which the catalog lists the stars' positions.
    pub epoch: f64,
    /// Every star of the catalog is at least this bright.
    pub limiting_magnitude: f64,
    pub stars: u64,
}

/// Maps a catalog into memory. The file must not change while it is
/// mapped, because reading past the end of a truncated file ends the
/// process.
pub fn open(path: &Path) -> Result<Catalog, Failure> {
    Catalog::open(path).map_err(|error| {
        Failure::Internal(format!("opening the catalog {}: {error}", path.display()))
    })
}

pub fn describe(catalog: &Catalog) -> Description {
    let header = catalog.header();
    // The header has no name of a release. Each release of Gaia measured
    // positions for an epoch of its own.
    let release = match header.epoch {
        2016.0 => "DR3",
        2017.5 => "DR4",
        _ => "",
    };
    Description {
        release: release.into(),
        epoch: header.epoch,
        limiting_magnitude: f64::from(header.mag_limit),
        stars: header.total_stars,
    }
}
