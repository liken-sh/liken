//! The facts about the people of a library: their ids and dates, their biography, and their
//! headshot. The entry of a person has the ledger of each, and its files.

mod deaths;
mod ids;
mod merge;
pub mod store;

use std::path::{Path, PathBuf};
use std::sync::Arc;

use volume::ledger::{Attempt, Item, Names};

use super::work::SELF;
use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::providers::Failed;
use crate::providers::tmdb::{self, Tmdb};
use store::named;

pub const RUNS: &[FactRun] = &[
    FactRun {
        fact: Fact::ContributorDeaths,
        run: deaths::run,
    },
    FactRun {
        fact: Fact::ContributorIds,
        run: ids::run,
    },
    FactRun {
        fact: Fact::ContributorBiography,
        run: |work| fill(work, Fact::ContributorBiography, biography),
    },
    FactRun {
        fact: Fact::ContributorHeadshot,
        run: |work| fill(work, Fact::ContributorHeadshot, headshot),
    },
];

/// The provider in a ledger for a file that was there before the fact.
const EXISTING: &str = "existing";

/// One person who lacks something.
struct Gap {
    /// The entry, relative to the root.
    path: String,
    folder: PathBuf,
    /// Empty only in the gap of the ids, for an entry that has an id of IMDb.
    tmdb: String,
    imdb: String,
    /// Whether the list of recent deaths is the only reason. The answer then changes nothing but
    /// the death and an id that the entry lacks.
    reread: bool,
}

fn gaps(work: &Work, fact: Fact) -> Result<Vec<Gap>, String> {
    let rows = work.rows(fact, None, |row| {
        let path: String = row.get(0)?;
        Ok(Gap {
            folder: work.root.join(&path),
            path,
            tmdb: row.get(1)?,
            imdb: row.get(2)?,
            reread: fact == Fact::ContributorIds && row.get(3)?,
        })
    })?;
    let can_be_asked =
        |gap: &Gap| !gap.path.is_empty() && !(gap.tmdb.is_empty() && gap.imdb.is_empty());
    Ok(rows.into_iter().filter(can_be_asked).collect())
}

/// One pass of a fact that asks TMDb about each person. `one` says whether it wrote something.
fn fill(work: &Arc<Work>, fact: Fact, one: fn(&Work, &Tmdb, &Gap) -> bool) -> Result<(), String> {
    let tmdb = Tmdb::new(&work.access, &work.account(fact, &tmdb::BLOCK)?);
    let gaps = gaps(work, fact)?;
    let mut written = 0;
    for gap in &gaps {
        work.ending.check()?;
        // The list of recent deaths is about the whole library, also in a Job for some folders.
        if gap.reread || work.in_scope(&gap.path) {
            written += usize::from(one(work, &tmdb, gap));
        }
    }
    work.say(&format!(
        "wrote the {} of {written} of the {} people that lacked it",
        fact.name(),
        gaps.len()
    ));
    Ok(())
}

fn biography(work: &Work, tmdb: &Tmdb, gap: &Gap) -> bool {
    let fact = Fact::ContributorBiography;
    if is_there(work, fact, gap, store::BIOGRAPHY) {
        return false;
    }
    let person = match tmdb.person(&gap.tmdb) {
        Ok(person) => person,
        Err(error) => return unanswered(work, fact, "person", gap, &error),
    };
    let text = person.biography.trim();
    if text.is_empty() {
        work.say(&format!(
            "the provider holds no biography of {}",
            named(&gap.path)
        ));
        return miss(work, fact, gap, result::NOTHING);
    }
    create(
        work,
        fact,
        gap,
        store::BIOGRAPHY,
        format!("{text}\n").as_bytes(),
    )
}

fn headshot(work: &Work, tmdb: &Tmdb, gap: &Gap) -> bool {
    let fact = Fact::ContributorHeadshot;
    if is_there(work, fact, gap, store::HEADSHOT) {
        return false;
    }
    let person = match tmdb.person(&gap.tmdb) {
        Ok(person) => person,
        Err(error) => return unanswered(work, fact, "person", gap, &error),
    };
    let address = person.headshot();
    if address.is_empty() {
        work.say(&format!(
            "the provider holds no headshot of {}",
            named(&gap.path)
        ));
        return miss(work, fact, gap, result::NOTHING);
    }
    match tmdb.file(&address) {
        Ok(picture) => create(work, fact, gap, store::HEADSHOT, &picture),
        Err(error) => {
            work.say(&format!(
                "could not read the headshot of {} from {address}: {error}",
                named(&gap.path)
            ));
            miss(work, fact, gap, result::ERROR)
        }
    }
}

/// Whether the entry has the file already, such as a biography that a person wrote. The provider is
/// then not asked. A volume that can't say it counts as one that has it.
fn is_there(work: &Work, fact: Fact, gap: &Gap, name: &str) -> bool {
    match gap.folder.join(name).try_exists() {
        Ok(false) => false,
        Ok(true) => {
            record(
                work,
                &gap.folder,
                fact,
                Some(answer_of(work, EXISTING, String::new())),
                result::FOUND,
            );
            true
        }
        Err(error) => {
            work.say(&format!(
                "could not read the {name} of {}: {error}",
                named(&gap.path)
            ));
            miss(work, fact, gap, result::ERROR);
            true
        }
    }
}

/// Writes a file of an entry, and keeps one that came since the look.
fn create(work: &Work, fact: Fact, gap: &Gap, name: &str, bytes: &[u8]) -> bool {
    let made = match work.volume.create_into(&gap.folder, name, bytes) {
        Ok(made) => made,
        Err(error) => {
            work.say(&format!(
                "could not write the {name} of {}: {error}",
                named(&gap.path)
            ));
            return miss(work, fact, gap, result::ERROR);
        }
    };
    let from = if made { tmdb::BLOCK.name } else { EXISTING };
    if made {
        work.say(&format!(
            "wrote the {name} of {} from {from}",
            named(&gap.path)
        ));
    }
    record(
        work,
        &gap.folder,
        fact,
        Some(answer_of(work, from, String::new())),
        result::FOUND,
    );
    made
}

/// Notes a request about a person that failed. TMDb answers 404 for a person whom it removed, which
/// is an answer, and it stands as long as one.
fn unanswered(work: &Work, fact: Fact, asked: &str, gap: &Gap, error: &Failed) -> bool {
    if error.answered_with(404) {
        work.say(&format!(
            "the provider holds no person under the TMDb id of {}",
            named(&gap.path)
        ));
        return miss(work, fact, gap, result::NOTHING);
    }
    work.say(&format!(
        "could not read the {asked} of {}: {error}",
        named(&gap.path)
    ));
    miss(work, fact, gap, result::ERROR)
}

/// Notes an attempt that wrote nothing, and is always false.
fn miss(work: &Work, fact: Fact, gap: &Gap, result: &str) -> bool {
    record(work, &gap.folder, fact, None, result);
    false
}

/// What the ledger says of an answer. `wrote` is the hash of the file, where the fact writes over
/// one.
fn answer_of(work: &Work, provider: &str, wrote: String) -> Item {
    Item {
        path: SELF.to_owned(),
        provider: Names::one(provider),
        wrote,
        written: if provider == EXISTING {
            Default::default()
        } else {
            work.now()
        },
        ..Item::default()
    }
}

/// Notes the answer and the attempt in one write, so no reader sees one without the other.
fn record(work: &Work, folder: &Path, fact: Fact, answer: Option<Item>, result: &str) {
    work.count(fact, result);
    let at = work.now();
    let noted = work.volume.update_ledger(folder, fact.name(), |ledger| {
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
            "could not record the {} attempt at {}: {error}",
            fact.name(),
            work.named(folder)
        ));
    }
    work.write_rows(fact, folder, result == result::FOUND);
}

#[cfg(test)]
mod tests;
