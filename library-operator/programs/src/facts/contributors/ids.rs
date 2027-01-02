//! The fact `contributor.ids`: the ids of a person in the other databases, and the dates of their
//! birth and death.

use std::sync::Arc;

use volume::{Contributor, Ids, content_hash, read_contributor, read_ledger};

use super::store::{FILE, TMDB, named};
use super::{Gap, Work, answer_of, deaths, fill, merge, miss, record, unanswered};
use crate::catalog::fact::{Fact, result};
use crate::facts::work::SELF;
use crate::providers::tmdb::{self, Person, Tmdb};

const FACT: Fact = Fact::ContributorIds;

pub(super) fn run(work: &Arc<Work>) -> Result<(), String> {
    fill(work, FACT, one)?;
    // A new id can show that two entries are one person. The facts after this one then fill the
    // entry that stays.
    merge::run(work)
}

fn one(work: &Work, tmdb: &Tmdb, gap: &Gap) -> bool {
    let name = named(&gap.path);
    let error = |line: String| {
        work.say(&line);
        miss(work, FACT, gap, result::ERROR)
    };
    let (held, bytes) = match read_contributor(&gap.folder.join(FILE)) {
        Ok(Some(held)) => held,
        Ok(None) => return error(format!("{name} is not on the volume")),
        Err(reason) => return error(format!("could not read {name}: {reason}")),
    };
    match edited(&gap.folder, &bytes) {
        Ok(false) => {}
        // The next list of deaths leaves such an entry out.
        Ok(true) if gap.reread => return false,
        Ok(true) => {
            work.say(&format!("another writer holds {name}, so this run left it"));
            return miss(work, FACT, gap, result::FIGHT);
        }
        Err(reason) => return error(format!("could not read the ledger of {name}: {reason}")),
    }
    let mut id = gap.tmdb.clone();
    if id.is_empty() {
        id = match tmdb.person_by_imdb(&gap.imdb) {
            Ok(Some(found)) => found,
            Ok(None) => {
                work.say(&format!(
                    "the provider names no person for the IMDb id {} of {name}",
                    gap.imdb
                ));
                return miss(work, FACT, gap, result::NOTHING);
            }
            Err(reason) => return error(format!("could not find the TMDb id of {name}: {reason}")),
        };
    }
    let person = match tmdb.person(&id) {
        Ok(person) => person,
        Err(reason) => return unanswered(work, FACT, "person", gap, &reason),
    };
    match tmdb.person_ids(&id) {
        Ok(ids) => write(work, gap, &held, &Answer { id, person, ids }),
        Err(reason) => unanswered(work, FACT, "ids", gap, &reason),
    }
}

/// Whether somebody changed an entry since this fact or a merge wrote it. An entry that the fact
/// never wrote is the one that the credits made.
pub(super) fn edited(folder: &std::path::Path, bytes: &[u8]) -> Result<bool, volume::Error> {
    let ledger = read_ledger(folder, FACT.name())?;
    let wrote = ledger
        .item_at(SELF)
        .map(|item| item.wrote.as_str())
        .unwrap_or_default();
    Ok(!wrote.is_empty() && wrote != content_hash(bytes))
}

/// What TMDb says of one person.
pub(super) struct Answer {
    pub id: String,
    pub person: Person,
    pub ids: Ids,
}

impl Answer {
    /// The entry with the answer in it. An id that it has stays, and so does a date that TMDb
    /// lacks.
    fn into(&self, held: &Contributor) -> Contributor {
        let mut filled = held.clone();
        filled.ids = self.ids.clone();
        filled
            .ids
            .entry(TMDB.to_owned())
            .or_insert_with(|| self.id.clone());
        let held_ids = held.ids.iter().filter(|(_, id)| !id.is_empty());
        filled
            .ids
            .extend(held_ids.map(|(scheme, id)| (scheme.clone(), id.clone())));
        for (date, stated) in [
            (&mut filled.born, &self.person.birthday),
            (&mut filled.died, &self.person.deathday),
        ] {
            if !stated.trim().is_empty() {
                *date = stated.trim().to_owned();
            }
        }
        filled
    }

    fn says_nothing(&self) -> bool {
        self.ids.is_empty() && self.person.birthday.is_empty() && self.person.deathday.is_empty()
    }
}

/// Writes the answer into the entry. It fills the file as it is now, because another cluster can
/// have added an id since the read.
fn write(work: &Work, gap: &Gap, held: &Contributor, answer: &Answer) -> bool {
    let (name, now) = (named(&gap.path), work.clock.now());
    if answer.says_nothing() && !deaths::withdrawn(held, answer, now) {
        work.say(&format!("the provider holds no ids or dates for {name}"));
        return miss(work, FACT, gap, result::NOTHING);
    }
    let mut changed = false;
    let written = work.volume.update(&gap.folder.join(FILE), |current| {
        let fresh = current.map_or_else(|| Ok(held.clone()), Contributor::parse)?;
        let mut entry = deaths::with_the_death(&fresh, answer.into(&fresh), answer, now);
        if gap.reread && !fresh.born.is_empty() {
            entry.born = fresh.born;
        }
        let filled = entry.to_yaml().into_bytes();
        changed = current != Some(filled.as_slice());
        Ok(changed.then_some(filled))
    });
    let written = match written {
        Ok(written) => written.unwrap_or_default(),
        Err(error) => {
            work.say(&format!("could not write {name}: {error}"));
            return miss(work, FACT, gap, result::ERROR);
        }
    };
    let from = tmdb::BLOCK.name;
    if changed {
        work.say(&format!("wrote the ids of {name} from {from}"));
    }
    record(
        work,
        &gap.folder,
        FACT,
        Some(answer_of(work, from, content_hash(&written))),
        result::FOUND,
    );
    changed
}
