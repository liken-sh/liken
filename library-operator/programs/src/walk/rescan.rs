//! The read of one title again, after something changed in its folder.

use std::collections::BTreeSet;
use std::path::Path;
use std::time::SystemTime;

use volume::Kind;

use super::{Folders, sets};
use crate::catalog::items::SETS;
use crate::catalog::{Catalog, marks};
use crate::log::Log;

/// How many rows of titles and files a rescan wrote, and how many rows left the catalog.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Rescanned {
    pub written: usize,
    pub removed: usize,
}

/// Reads the folder of one title, writes its rows, and deletes those that the folder no longer has.
/// A folder that is gone loses all of its rows, and one that can't be read in full loses none.
pub fn rescan(
    catalog: &Catalog,
    folders: &Folders,
    folder: &Path,
    log: &Log,
) -> Result<Rescanned, String> {
    let named = folders.opaque(folder);
    let (library, relative) = (&folders.library, folders.relative(folder));
    // A walk beside this one keeps what has a mark from after its beginning.
    let epoch = marks::time_of(SystemTime::now());
    let Some(rows) = folders.read(folder) else {
        return Ok(Rescanned::default());
    };
    rows.log_unread(folders, log);
    if rows.read_error {
        return Err(format!("could not read {named} in full"));
    }

    // A film that leaves its set can leave it empty, so the sets of before count too.
    let mut affected = BTreeSet::new();
    if folders.kind == Kind::Movies {
        let held = "SELECT set_id FROM movies WHERE library = ?1 AND (path = ?2 OR (path >= ?2 || '/' AND path < ?2 || '0')) \
             AND set_id <> ''";
        let held =
            catalog.column::<String>(held, &[library.clone().into(), relative.clone().into()]);
        affected.extend(held.map_err(|error| format!("read the sets of a rescan: {error}"))?);
        affected.extend(
            rows.movies
                .iter()
                .map(|movie| movie.set_id.clone())
                .filter(|id| !id.is_empty()),
        );
    }

    rows.write(catalog, library, epoch)
        .map_err(|error| format!("write a rescan: {error}"))?;
    let removed = catalog
        .prune_folder(library, &relative, epoch)
        .map_err(|error| format!("prune a rescan: {error}"))?;
    let marks: Vec<String> = affected
        .iter()
        .map(|id| format!("{}{id}", SETS.mark.unwrap_or_default()))
        .collect();
    catalog.marks()?.mark(&marks, epoch)?;
    sets::derive(catalog, library, &affected)
        .map_err(|error| format!("write the sets of a rescan: {error}"))?;

    rows.reopened.log_all(folders, log);
    let written = rows.items() + rows.files.len();
    log.line(&match (written, removed) {
        (0, 0) => format!("rescanned {named}: no change"),
        _ => format!("rescanned {named}: wrote {written}, removed {removed}"),
    });
    Ok(Rescanned { written, removed })
}
