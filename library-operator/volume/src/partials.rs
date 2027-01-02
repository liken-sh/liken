//! The files in `.liken` that a stopped writer did not finish.

use std::fs::{self, Metadata};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use crate::names::{self, APPEARANCES, DIALOGUE, LIKEN, TITLES};

const RECORDS: [&str; 3] = [APPEARANCES, TITLES, DIALOGUE];

// Four times as long as the longest writer runs, which looks for faces in a film
// and stops after 6 hours. A writer changes its file as it goes, so an unfinished
// file that is older has no writer.
const STALE_AFTER: Duration = Duration::from_secs(24 * 60 * 60);

/// The partial files that nobody changed for a day, in the `.liken` directory of
/// a title and in the directories below it where a tool keeps its records. A
/// directory that can't be read has none, and a later walk finds them.
pub fn stale_partials(liken: &Path, now: SystemTime) -> Vec<PathBuf> {
    let directories = std::iter::once(liken.to_owned()).chain(RECORDS.map(|name| liken.join(name)));
    directories
        .filter_map(|directory| fs::read_dir(directory).ok())
        .flat_map(|entries| sorted(entries.flatten()))
        .filter(|entry| {
            // Only such a name costs a look at the file.
            names::is_partial(&entry.file_name().to_string_lossy())
                && entry
                    .metadata()
                    .is_ok_and(|found| found.is_file() && is_stale(&found, now))
        })
        .map(|entry| entry.path())
        .collect()
}

pub(crate) fn sorted(entries: impl Iterator<Item = fs::DirEntry>) -> Vec<fs::DirEntry> {
    let mut entries: Vec<_> = entries.collect();
    entries.sort_by_key(fs::DirEntry::file_name);
    entries
}

pub(crate) fn is_under_liken(directory: &Path) -> bool {
    let liken = if RECORDS.contains(&names::base(directory).as_str()) {
        directory.parent()
    } else {
        Some(directory)
    };
    liken.is_some_and(|liken| names::base(liken) == LIKEN)
}

pub(crate) fn is_stale(found: &Metadata, now: SystemTime) -> bool {
    let age = found
        .modified()
        .ok()
        .and_then(|modified| now.duration_since(modified).ok());
    age.is_some_and(|age| age > STALE_AFTER)
}
