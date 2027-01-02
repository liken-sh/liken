//! The other names of a movie or a series, which the search of the media browser finds it by.
//!
//! `title.akas` has every name of every title. The fact keeps those that somebody who reads English
//! is likely to type: the original title, the English ones, and those of the US and the UK that
//! IMDb gives no language. It leaves the rest, such as the Spanish title for the US.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::SystemTime;

use volume::ledger::{AlternateTitle, Attempt, Names};

use super::{datasets, ids_at_imdb, time_or_none, took};
use crate::catalog::fact::{Fact, result};
use crate::facts::work::SELF;
use crate::facts::{Title, Work};
use crate::letters;
use crate::opaque::opaque_id;
use crate::providers::imdb::{Row, TITLE_AKAS};

const FACT: Fact = Fact::AlternateTitles;

/// The most names of one title. A search finds a title by each of them, and one with many would
/// crowd out the others.
const MOST: usize = 5;

/// Whether a read of `title.akas` failed in this container. The titles then keep their gaps.
#[derive(Default)]
struct Unread(AtomicBool);

/// The row, if its name is one that the fact keeps.
fn name_in(row: Row<'_>) -> Option<AlternateTitle> {
    let (region, language, original) = (row.cell(3), row.cell(4), row.cell(7) == b"1");
    let english = language == b"en" || (language.is_empty() && matches!(region, b"US" | b"GB"));
    (original || english).then(|| AlternateTitle {
        title: row.text(2).trim().to_owned(),
        region: row.text(3).into_owned(),
        language: row.text(4).into_owned(),
        original,
    })
}

/// The letters and the digits in lower case, which is what a search compares.
fn key_of(title: &str) -> String {
    let kept = title
        .chars()
        .filter(|one| letters::is_letter(*one) || letters::is_digit(*one));
    nfo::case::lower(&kept.collect::<String>())
}

/// The names to keep: the original one first, and then the others in IMDb's order, without any that
/// says the same as the title or as one before it.
fn chosen(names: &[AlternateTitle], title: &str) -> Vec<AlternateTitle> {
    let mut said = HashSet::from([key_of(title), String::new()]);
    let (original, others): (Vec<_>, Vec<_>) = names.iter().partition(|name| name.original);
    let all = original.into_iter().chain(others);
    all.filter(|name| said.insert(key_of(&name.title)))
        .take(MOST)
        .cloned()
        .collect()
}

pub fn run(work: &Arc<Work>) -> Result<(), String> {
    let unread = work.kept(Unread::default);
    if unread.0.load(Ordering::Relaxed) {
        return Ok(());
    }
    let ids = work.gap(FACT)?;
    if ids.is_empty() {
        return Ok(());
    }
    let at_imdb = ids_at_imdb(work)?;
    let wanted: HashSet<&[u8]> = ids
        .iter()
        .filter_map(|id| at_imdb.get(id))
        .filter(|id| !id.is_empty())
        .map(String::as_bytes)
        .collect();
    if wanted.is_empty() {
        return Ok(());
    }
    let began = work.clock.running();
    let mut names: HashMap<String, Vec<AlternateTitle>> = HashMap::new();
    let read = datasets(work).read(TITLE_AKAS, &mut |row| {
        if wanted.contains(row.cell(0)) {
            names
                .entry(row.text(0).into_owned())
                .or_default()
                .extend(name_in(row));
        }
    });
    let modified = match read {
        Ok(modified) => modified,
        Err(error) => {
            unread.0.store(true, Ordering::Relaxed);
            work.say(&format!(
                "could not read the IMDb datasets, so this run leaves the {} gap: {error}",
                FACT.name()
            ));
            return Ok(());
        }
    };
    work.say(&format!(
        "read {TITLE_AKAS} in {} and found {} of the {} titles the gap asks for",
        took(work, began),
        names.len(),
        wanted.len()
    ));
    let mut written = 0;
    for id in &ids {
        work.ending.check()?;
        let Some(imdb) = at_imdb.get(id).filter(|imdb| !imdb.is_empty()) else {
            continue;
        };
        let Some(title) = work.title(id)?.filter(|title| work.in_scope(&title.path)) else {
            continue;
        };
        let held = names.get(imdb);
        let chosen = chosen(held.map_or(&[], Vec::as_slice), &title.name);
        written += usize::from(!chosen.is_empty());
        record(work, &title, held.is_some(), &chosen, modified);
    }
    work.say(&format!(
        "wrote the {} of {written} of the {} titles that lacked them",
        FACT.name(),
        ids.len()
    ));
    Ok(())
}

/// Notes the names and the attempt in one write. A title that the file has is found, even where no
/// name of it is kept, because the next read says the same.
fn record(
    work: &Work,
    title: &Title,
    held: bool,
    names: &[AlternateTitle],
    modified: Option<SystemTime>,
) {
    let result = if held { result::FOUND } else { result::NOTHING };
    work.count(FACT, result);
    let folder = work.folder(&title.path);
    let attempt = Attempt {
        path: SELF.to_owned(),
        at: work.now(),
        result: result.to_owned(),
        provider: if held {
            Names::one("imdb")
        } else {
            Names::default()
        },
        dataset_modified: time_or_none(modified),
        ..Attempt::default()
    };
    let noted = work.volume.update_ledger(&folder, FACT.name(), |ledger| {
        ledger.alternate_titles = names.to_vec();
        ledger.note_attempt(attempt.clone());
    });
    match noted {
        Ok(()) => work.write_rows(FACT, &folder, held),
        Err(error) => {
            work.say(&format!(
                "could not record the {} of {}: {error}",
                FACT.name(),
                opaque_id(&title.id)
            ));
        }
    }
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::providers::imdb::rows_of_a_text;

    #[derive(Deserialize)]
    struct Recorded {
        title: String,
        rows: String,
        chosen: Option<Vec<Chosen>>,
    }

    #[derive(Debug, Deserialize, PartialEq)]
    struct Chosen {
        title: String,
        #[serde(default)]
        region: String,
        #[serde(default)]
        language: String,
        #[serde(default)]
        original: bool,
    }

    #[test]
    fn the_names_are_those_that_were_recorded() {
        let recorded: Vec<Recorded> =
            serde_json::from_str(include_str!("../../../testdata/imdb/alternates.json")).unwrap();
        for one in recorded {
            let mut names = Vec::new();
            rows_of_a_text(&one.rows, &mut |row| names.extend(name_in(row)));
            let chosen = chosen(&names, &one.title).into_iter().map(|name| Chosen {
                title: name.title,
                region: name.region,
                language: name.language,
                original: name.original,
            });
            assert_eq!(
                chosen.collect::<Vec<_>>(),
                one.chosen.unwrap_or_default(),
                "{}",
                one.title
            );
        }
    }
}
