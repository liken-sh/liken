//! The facts that write elements of a title's `.nfo` file: the overview, the tagline, the
//! certification, the ratings, and the credits.
//!
//! The file belongs to the person who keeps the library, and other programs write it too. Each fact
//! owns some elements and changes no other byte. Its ledger has a hash of what it wrote, and a fact
//! whose elements have another hash now leaves them and notes a fight.

pub(super) mod answer;
mod credits;
pub(super) mod episode;
mod group;
pub(super) mod line;
mod markup;
mod omdb;
mod tagline;
mod title;
mod tmdb;
mod tvmaze;

use std::sync::Arc;

use super::{FactRun, Work, imdb};
use crate::catalog::fact::{Fact, result};
use line::Line;
use title::{Filled, Filling};

pub const RUNS: &[FactRun] = &[
    FactRun {
        fact: Fact::Overview,
        run: |work| run(work, Fact::Overview),
    },
    FactRun {
        fact: Fact::Tagline,
        run: |work| run(work, Fact::Tagline),
    },
    FactRun {
        fact: Fact::Certification,
        run: |work| run(work, Fact::Certification),
    },
    FactRun {
        fact: Fact::RatingTmdb,
        run: |work| run(work, Fact::RatingTmdb),
    },
    FactRun {
        fact: Fact::RatingImdb,
        run: |work| run(work, Fact::RatingImdb),
    },
    FactRun {
        fact: Fact::RatingRottenTomatoes,
        run: |work| run(work, Fact::RatingRottenTomatoes),
    },
    FactRun {
        fact: Fact::RatingMetacritic,
        run: |work| run(work, Fact::RatingMetacritic),
    },
    FactRun {
        fact: Fact::Credits,
        run: |work| run(work, Fact::Credits),
    },
];

fn run(work: &Arc<Work>, fact: Fact) -> Result<(), String> {
    let line = work.kept(|| Line::of(work));
    if line.is_empty() {
        return Err(format!(
            "no provider key reached this container, and the {} fact cannot ask without one",
            fact.name()
        ));
    }
    fill_gap(work, fact, &line)?;
    if fact == Fact::Credits {
        credits::move_all(work)?;
    }
    Ok(())
}

/// What one pass over a gap did.
#[derive(Default)]
struct Counts {
    answered: usize,
    /// The files that changed. A file that already had the answer is not one of them.
    wrote: usize,
    fights: usize,
}

impl Counts {
    fn add(&mut self, filled: Filled) {
        self.answered += usize::from(filled.result == Some(result::FOUND));
        self.fights += usize::from(filled.result == Some(result::FIGHT));
        self.wrote += usize::from(filled.wrote);
    }
}

fn fill_gap(work: &Arc<Work>, fact: Fact, line: &Line) -> Result<(), String> {
    let ids = work.gap(fact)?;
    imdb::cover(work, fact, &ids);
    let (mut counts, mut left) = (Counts::default(), 0);
    for id in &ids {
        work.ending.check()?;
        // Only the datasets of IMDb rate episodes.
        if id.starts_with("episode:") {
            counts.add(episode::fill(work, id));
            continue;
        }
        let Some(title) = work.title(id)?.filter(|title| work.in_scope(&title.path)) else {
            continue;
        };
        if !line.is_live(fact) {
            left += 1;
            continue;
        }
        let filling = Filling::new(work, fact, &title);
        let filled = if fact == Fact::Tagline {
            filling.fill_tagline(line)
        } else {
            filling.fill(line)
        };
        left += usize::from(filled.result.is_none());
        counts.add(filled);
    }
    let (
        fact,
        Counts {
            answered,
            wrote,
            fights,
        },
    ) = (fact.name(), counts);
    work.say(&format!(
        "answered the {fact} of {answered} of the {} titles that lacked it and changed {wrote} .nfo files, \
         with {fights} held by another writer",
        ids.len()
    ));
    if left > 0 {
        work.say(&format!(
            "left the {fact} of {left} titles for the next run, because no provider can answer again in this run"
        ));
    }
    Ok(())
}

#[cfg(test)]
mod answers_tests;
#[cfg(test)]
mod credits_tests;
#[cfg(test)]
mod tests;
