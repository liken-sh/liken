//! The fact `keywords`: what a movie or a series is about, in the keywords of TMDb and the classes
//! of Wikidata. They are the `<tag>` elements of the `.nfo` file, which Kodi and Jellyfin read too,
//! and the walk scores the themes of the title from them. Every source is asked, and the answer is
//! what any of them gave.

mod classes;
pub mod merge;

use std::path::Path;
use std::sync::Arc;

use volume::ledger::{Attempt, Keyword, Names};
use volume::{Ids, read_ledger};

use super::work::SELF;
use super::{FactRun, Title, Work};
use crate::catalog::fact::{Fact, result};
use crate::opaque::opaque_id;
use crate::providers::tmdb::{self, Tmdb};
use crate::providers::wikidata;
use classes::Classes;
use merge::{Answer, Merge, Said};

const FACT: Fact = Fact::Keywords;

pub const RUNS: &[FactRun] = &[FactRun { fact: FACT, run }];

/// The sources that answer this fact. The container has other sources for its other facts.
const SOURCES_VARIABLE: &str = "KEYWORD_SOURCES";

enum Source {
    Tmdb(Tmdb),
    Wikidata(Classes),
}

/// The sources live as long as the container, so the classes of Wikidata are read once.
struct Sources(Vec<Source>);

impl Sources {
    fn of(work: &Work) -> Self {
        let named = work.environment.names(SOURCES_VARIABLE);
        let accounts = work.accounts(&named, &[&tmdb::BLOCK, &wikidata::BLOCK]);
        let source = |account: &crate::providers::Account| {
            if account.block.name == tmdb::BLOCK.name {
                Source::Tmdb(Tmdb::new(&work.access, account))
            } else {
                Source::Wikidata(Classes::new(work, account))
            }
        };
        Self(accounts.iter().map(source).collect())
    }
}

fn run(work: &Arc<Work>) -> Result<(), String> {
    let sources = work.kept(|| Sources::of(work));
    if sources.0.is_empty() {
        return Err(format!(
            "no source of the {} fact reached this container: name a Ready MetadataProvider \
             that serves it in spec.sources of the Library",
            FACT.name()
        ));
    }
    let ids = work.gap(FACT)?;
    let mut written = 0;
    for id in &ids {
        work.ending.check()?;
        let title = work.title(id)?.filter(|title| work.in_scope(&title.path));
        written += usize::from(title.is_some_and(|title| one(work, &sources.0, &title)));
    }
    work.say(&format!(
        "found the {} of {written} of the {} titles the gap held",
        FACT.name(),
        ids.len()
    ));
    Ok(())
}

/// A document without a root element is one that another program is writing now. It says nothing
/// about the title, which is asked about again after the time of an error.
const WITHOUT_A_ROOT: &str = "the .nfo file has no root element";

/// Reads the `.nfo` file, and tries an edit on it. A file that takes no tag is no reason to ask a
/// source.
fn document_of(path: &Path) -> Result<Vec<u8>, String> {
    let document = std::fs::read(path).map_err(|error| error.to_string())?;
    if !nfo::has_root_element(&document) {
        return Err(WITHOUT_A_ROOT.to_owned());
    }
    nfo::edit_tags(&document, &["liken".to_owned()], &[]).map_err(|error| error.to_string())?;
    Ok(document)
}

/// One title, and whether a source gave it a keyword.
fn one(work: &Work, sources: &[Source], title: &Title) -> bool {
    let folder = work.folder(&title.path);
    let (path, _) = work.nfo_file(&folder);
    let failed = |line: String, from: &Names| {
        work.say(&line);
        record(work, &folder, None, result::ERROR, from);
        false
    };
    let document = match document_of(&path) {
        Ok(document) => document,
        Err(error) => {
            let line = format!(
                "could not read or edit the .nfo file of {}: {error}",
                opaque_id(&title.id)
            );
            return failed(line, &Names::default());
        }
    };
    let ids = Ids(nfo::ids(&document));
    let answers: Vec<Answer> = sources
        .iter()
        .map(|source| ask(work, source, title, &ids))
        .collect();
    // Where Wikidata is the only source and doesn't answer, an attempt would be a write in every
    // folder of the library to say one thing. The gaps stay open for the next run.
    let Some((result, from)) = outcome(&answers) else {
        return false;
    };
    if result == result::ERROR {
        record(work, &folder, None, result, &from);
        return false;
    }
    match write(work, &folder, &path, &answers) {
        Ok(entries) => {
            let found = !entries.is_empty();
            record(work, &folder, Some(entries), result, &from);
            found
        }
        Err(error) => failed(
            format!(
                "could not write the {} of {}: {error}",
                FACT.name(),
                opaque_id(&title.id)
            ),
            &from,
        ),
    }
}

fn ask(work: &Work, source: &Source, title: &Title, ids: &Ids) -> Answer {
    match source {
        Source::Tmdb(tmdb) => {
            let id = ids
                .get("tmdb")
                .and_then(|id| id.parse().ok())
                .filter(|id: &i64| *id > 0);
            let said = match id.map(|id| tmdb.keywords(work.kind, id)) {
                None => Said::NoId,
                Some(Ok(names)) => Said::Names(names),
                Some(Err(error)) => {
                    work.say(&format!(
                        "could not ask for the {} of {}: {error}",
                        FACT.name(),
                        opaque_id(&title.id)
                    ));
                    Said::Failed
                }
            };
            Answer {
                source: tmdb::BLOCK.name,
                said,
            }
        }
        // The classes say once why they can't be read.
        Source::Wikidata(classes) => Answer {
            source: wikidata::BLOCK.name,
            said: match ids.get("imdb").map(|id| classes.tags_of(work, id)) {
                None => Said::NoId,
                Some(Ok(names)) => Said::Names(names),
                Some(Err(_)) => Said::Failed,
            },
        },
    }
}

/// The result of an attempt, and the sources that gave a keyword. None is no attempt at all.
fn outcome(answers: &[Answer]) -> Option<(&'static str, Names)> {
    let (mut answered, mut failed, mut unread) = (false, false, false);
    let mut gave = Names::default();
    for answer in answers {
        match &answer.said {
            Said::NoId => {}
            Said::Failed if answer.source == wikidata::BLOCK.name => unread = true,
            Said::Failed => failed = true,
            Said::Names(names) => {
                answered = true;
                if !names.is_empty() {
                    gave.push(answer.source.to_owned());
                }
            }
        }
    }
    match (answered, failed, unread) {
        (false, false, true) => None,
        (false, true, _) => Some((result::ERROR, Names::default())),
        (_, true, _) | (_, _, true) => Some((result::PARTIAL, gave)),
        _ if !gave.is_empty() => Some((result::FOUND, gave)),
        _ => Some((result::NOTHING, gave)),
    }
}

/// Writes the tags under the lock of the file, where one changes, and returns the new list of the
/// ledger. The ledger names the tags first, as pending.
fn write(
    work: &Work,
    folder: &Path,
    path: &Path,
    answers: &[Answer],
) -> Result<Vec<Keyword>, volume::Error> {
    let _lock = work.volume.lock_nfo(path)?;
    let mut entries = Vec::new();
    work.volume.update(path, |held| {
        let document = held.filter(|held| nfo::has_root_element(held));
        let document = document.ok_or_else(|| volume::Error::other(WITHOUT_A_ROOT))?;
        let ledger = read_ledger(folder, FACT.name())?;
        let tags = nfo::tags(document).map_err(volume::Error::other)?;
        let merge = Merge::of(&ledger.keywords, &tags, answers);
        entries.clone_from(&merge.entries);
        if merge.add.is_empty() && merge.drop.is_empty() {
            return Ok(None);
        }
        let edited =
            nfo::edit_tags(document, &merge.add, &merge.drop).map_err(volume::Error::other)?;
        work.volume.update_ledger(folder, FACT.name(), |ledger| {
            ledger.keywords = merge.pending(&ledger.keywords);
        })?;
        Ok(Some(edited))
    })?;
    Ok(entries)
}

/// Notes the attempt and the list. An attempt that failed says nothing about the keywords from
/// before, so it has no list.
fn record(work: &Work, folder: &Path, entries: Option<Vec<Keyword>>, result: &str, from: &Names) {
    work.count(FACT, result);
    let at = work.now();
    let noted = work.volume.update_ledger(folder, FACT.name(), |ledger| {
        if let Some(entries) = &entries {
            ledger.keywords.clone_from(entries);
        }
        ledger.note_attempt(Attempt {
            path: SELF.to_owned(),
            at,
            result: result.to_owned(),
            provider: from.clone(),
            ..Attempt::default()
        });
    });
    if let Err(error) = noted {
        work.say(&format!(
            "could not record the {} of {}: {error}",
            FACT.name(),
            work.named(folder)
        ));
        return;
    }
    work.write_rows(FACT, folder, result != result::ERROR);
}

#[cfg(test)]
mod tests;
