//! The fact `identity`: the ids of a movie or a series at the providers, in its `.nfo` file.
//!
//! Every provider finds a title by an id. A title without one is searched by its name (`ladder`).
//! A title with one is never searched, because a name could contradict the id that a person or a
//! program wrote: TMDb says which other ids belong to it (`others`).

mod episodes;
mod ladder;
mod name;
mod others;

use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use volume::Ids;
use volume::ledger::{Attempt, Item};
use volume::names::Kind;

use super::work::SELF;
use super::{FactRun, Title, Work};
use crate::catalog::fact::{Fact, result};
use crate::opaque::opaque_id;
use crate::providers::tmdb::{self, Tmdb};
use ladder::{Found, Search};

const FACT: Fact = Fact::Identity;

pub const RUNS: &[FactRun] = &[FactRun { fact: FACT, run }];

fn run(work: &Arc<Work>) -> Result<(), String> {
    let tmdb = Tmdb::new(&work.access, &work.account(FACT, &tmdb::BLOCK)?);
    let ids = work.gap(FACT)?;
    let mut asked = 0;
    for id in &ids {
        work.ending.check()?;
        let Some(title) = work.title(id)?.filter(|title| work.in_scope(&title.path)) else {
            continue;
        };
        let held = volume::Ids(work.title_ids(id)?);
        if others::can_be_found_by(work.kind, &held) {
            others::fill(work, &tmdb, &title, held);
        } else if !(held.is_empty() && others::restore_lost(work, &title)) {
            search(work, &tmdb, &title);
        }
        asked += 1;
    }
    work.say(&format!(
        "asked the provider about {asked} of the {} titles missing an id",
        ids.len()
    ));
    Ok(())
}

/// Searches one title by its name.
fn search(work: &Work, tmdb: &Tmdb, title: &Title) {
    let folder = work.folder(&title.path);
    let name = opaque_id(&title.id);
    let found = ladder::climb(
        tmdb,
        Search {
            kind: work.kind,
            title: title.name.clone(),
            year: title.year,
            length: length_of(work, title, &folder),
            episodes: episodes::clues(work, &folder),
        },
    );
    match found {
        Err(error) => {
            work.say(&format!("could not identify {name}: {error}"));
            record(work, &folder, None, result::ERROR);
        }
        Ok(Found::One { id, reason }) => {
            others::write_found(work, tmdb, title, Ids::default(), id, reason)
        }
        Ok(Found::Several(candidates)) if !candidates.is_empty() => {
            work.say(&format!(
                "{name} waits for a person, with {} candidates",
                candidates.len()
            ));
            let item = Item {
                candidates,
                ..of_the_title()
            };
            record(work, &folder, Some(item), result::CANDIDATES);
        }
        Ok(Found::Several(_)) => {
            work.say(&format!("no provider named {name}"));
            record(work, &folder, None, result::NOTHING);
        }
    }
}

/// The length of a movie. Where the catalog has none, the `.nfo` file can have it: the phase
/// `probe` of this Job writes it there. Zero is unknown.
fn length_of(work: &Work, title: &Title, folder: &Path) -> Duration {
    let seconds = if title.seconds > 0 {
        title.seconds
    } else if work.kind == Kind::Movies {
        let document = std::fs::read(work.nfo_file(folder).0).unwrap_or_default();
        nfo::read_movie(&document).map_or(0, |movie| movie.duration)
    } else {
        0
    };
    Duration::from_secs(u64::try_from(seconds).unwrap_or(0))
}

fn of_the_title() -> Item {
    Item {
        path: SELF.to_owned(),
        ..Item::default()
    }
}

/// Notes the answer and the attempt in one write. After a new id, the folder is read again as a
/// whole.
fn record(work: &Work, folder: &Path, answer: Option<Item>, result: &str) {
    work.count(FACT, result);
    let at = work.now();
    let noted = work.volume.update_ledger(folder, FACT.name(), |ledger| {
        if let Some(answer) = &answer {
            ledger.note_item(answer.clone());
        }
        ledger.note_attempt(Attempt {
            path: SELF.to_owned(),
            at,
            result: result.to_owned(),
            ..Attempt::default()
        });
    });
    if let Err(error) = noted {
        work.say(&format!(
            "could not record the identity attempt at {}: {error}",
            work.named(folder)
        ));
    }
    if matches!(result, result::FOUND | result::PARTIAL) {
        work.rescan(folder);
    } else {
        work.write_rows(FACT, folder, false);
    }
}

#[cfg(test)]
mod tests;
