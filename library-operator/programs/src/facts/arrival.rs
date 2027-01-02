//! The fact `arrival`: when each video came into the library.
//!
//! The time is the one at which the file last changed its place or its data. The ledger keeps the
//! first one that was read, so a later copy of the library does not make every video new.

use std::path::{Path, PathBuf};
use std::sync::Arc;

use volume::Time;
use volume::ledger::{Arrival, Attempt};

use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::catalog::titles::AttemptRow;

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::Arrival,
    run,
}];

fn run(work: &Arc<Work>) -> Result<(), String> {
    let paths = work.gap(Fact::Arrival)?;
    let mut stamped = 0;
    for (folder, entries) in by_folder(work, &paths) {
        work.ending.check()?;
        stamped += stamp(work, &folder, &entries);
    }
    work.say(&format!(
        "stamped {stamped} of the {} files with no arrival",
        paths.len()
    ));
    Ok(())
}

/// The files of each folder with a ledger, which is one write, in the order of the gap.
fn by_folder(work: &Work, paths: &[String]) -> Vec<(PathBuf, Vec<String>)> {
    let mut folders: Vec<(PathBuf, Vec<String>)> = Vec::new();
    for path in paths.iter().filter(|path| work.in_scope(path)) {
        let (folder, entry) = volume::names::liken_folder_for(work.kind, &work.folder(path));
        match folders.iter_mut().find(|(held, _)| *held == folder) {
            Some((_, entries)) => entries.push(entry),
            None => folders.push((folder, vec![entry])),
        }
    }
    folders
}

/// Notes the time of each file that the ledger doesn't have yet, and returns how many those were.
fn stamp(work: &Work, folder: &Path, entries: &[String]) -> usize {
    let now = work.now();
    let (mut stamped, mut results) = (0, Vec::new());
    let written = work
        .volume
        .update_ledger(folder, Fact::Arrival.name(), |ledger| {
            // It runs again when another writer changed the ledger first.
            (stamped, results) = (0, Vec::new());
            for entry in entries {
                let mut result = result::FOUND;
                if !ledger.files.iter().any(|file| file.path == *entry) {
                    match volume::identity::change_time(&folder.join(entry)) {
                        Ok(at) => {
                            ledger.files.push(Arrival {
                                path: entry.clone(),
                                at: Time::from_unix(at),
                            });
                            stamped += 1;
                        }
                        Err(error) => {
                            let file = work.named(folder.join(entry));
                            work.say(&format!(
                                "could not read the change time of {file}: {error}"
                            ));
                            result = result::ERROR;
                        }
                    }
                }
                ledger.note_attempt(Attempt {
                    path: entry.clone(),
                    at: now,
                    result: result.to_owned(),
                    ..Attempt::default()
                });
                results.push(result);
            }
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not write the arrival ledger at {}: {error}",
            work.named(folder)
        ));
        note_the_refusal(work, folder, entries, now);
        return 0;
    }
    for result in results {
        work.count(Fact::Arrival, result);
    }
    work.write_rows(Fact::Arrival, folder, true);
    stamped
}

/// Writes the attempts straight into the catalog where the volume refused the ledger. The next walk
/// removes them, so such a volume is tried once for each walk.
fn note_the_refusal(work: &Work, folder: &Path, entries: &[String], now: Time) {
    let folder_path = folder
        .strip_prefix(&work.root)
        .unwrap_or(folder)
        .to_string_lossy();
    let attempt = |entry: &String| AttemptRow {
        item: if folder_path.is_empty() {
            entry.clone()
        } else {
            format!("{folder_path}/{entry}")
        },
        fact: Fact::Arrival.name().to_owned(),
        at: now.unix(),
        result: result::ERROR.to_owned(),
        ..AttemptRow::default()
    };
    work.count_all(Fact::Arrival, result::ERROR, entries.len());
    if let Err(error) = work.write_attempts(&entries.iter().map(attempt).collect::<Vec<_>>()) {
        work.say(&format!(
            "could not write the arrival attempt rows of {}: {error}",
            work.named(folder)
        ));
    }
}

#[cfg(test)]
mod tests;
