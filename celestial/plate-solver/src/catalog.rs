//! The catalog of stars that a solve matches against.

use std::path::Path;

pub use celestial_catalog::query::catalog::Catalog;
use plate_solver_questions::ready;

use crate::failure::Failure;

/// Maps a catalog into memory. The file must not change while it is
/// mapped, because reading past the end of a truncated file ends the
/// process.
pub fn open(path: &Path) -> Result<Catalog, Failure> {
    Catalog::open(path).map_err(|error| {
        Failure::Internal(format!("opening the catalog {}: {error}", path.display()))
    })
}

pub fn describe(catalog: &Catalog) -> ready::Catalog {
    let header = catalog.header();
    // The header has no name of a release. Each release of Gaia measured
    // positions for an epoch of its own.
    let release = match header.epoch {
        2016.0 => "DR3",
        2017.5 => "DR4",
        _ => "",
    };
    ready::Catalog {
        release: release.into(),
        epoch: header.epoch,
        limiting_magnitude: f64::from(header.mag_limit),
        stars: header.total_stars,
    }
}
