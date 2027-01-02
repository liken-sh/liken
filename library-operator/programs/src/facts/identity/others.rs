//! The ids that a title lacks once it has one. Radarr, Sonarr, or a person often writes the id of
//! one database alone.

use std::path::Path;

use volume::Ids;
use volume::ledger::{Candidate, Item};
use volume::names::Kind;

use super::{FACT, Title, Work, of_the_title, record};
use crate::catalog::fact::result;
use crate::opaque::opaque_id;
use crate::providers::Failed;
use crate::providers::tmdb::{Found, Tmdb};

const TMDB: &str = "tmdb";

/// The ids by which TMDb finds a title, in the order in which it is asked.
fn finds_by(kind: Kind) -> [&'static str; 2] {
    match kind {
        Kind::Series => ["tvdb", "imdb"],
        Kind::Movies | Kind::Franchises => ["imdb", "tvdb"],
    }
}

fn has(ids: &Ids, provider: &str) -> bool {
    ids.get(provider).is_some_and(|id| !id.is_empty())
}

/// Whether a title has an id from which TMDb knows the others.
pub(super) fn can_be_found_by(kind: Kind, held: &Ids) -> bool {
    has(held, TMDB) || finds_by(kind).iter().any(|provider| has(held, provider))
}

/// Writes the ids that a title lacks. It keeps those that it has.
pub(super) fn fill(work: &Work, tmdb: &Tmdb, title: &Title, held: Ids) {
    let folder = work.folder(&title.path);
    if has(&held, TMDB) {
        return write_others(work, tmdb, title, held, "its tmdb id".to_owned(), false);
    }
    if restore(work, title, &held) {
        return;
    }
    let name = opaque_id(&title.id);
    let mut found = match find(work.kind, tmdb, &held) {
        Ok(found) => found,
        Err(error) => {
            work.say(&format!("could not find {name} by its ids: {error}"));
            return record(work, &folder, None, result::ERROR);
        }
    };
    match found.len() {
        0 => {
            work.say(&format!("tmdb names no title for the ids of {name}"));
            record(work, &folder, None, result::NOTHING);
        }
        1 => {
            let (title_on_tmdb, calls) = found.remove(0);
            write_found(
                work,
                tmdb,
                title,
                held,
                title_on_tmdb.id,
                format!("find by {}", calls.join(" and ")),
            );
        }
        titles => {
            work.say(&format!(
                "{name} waits for a person, because its ids name {titles} titles on tmdb"
            ));
            let candidate = |(title, calls): &(Found, Vec<String>)| Candidate {
                id: Ids::from([(TMDB, title.id.to_string().as_str())]),
                title: title.name().to_owned(),
                year: title.year(),
                receipt: [("find".to_owned(), calls.join(" and "))].into(),
            };
            let item = Item {
                candidates: found.iter().map(candidate).collect(),
                ..of_the_title()
            };
            record(work, &folder, Some(item), result::CANDIDATES);
        }
    }
}

/// The titles that the ids name, each with the ids that named it, such as `tvdb 800001`. Every id is
/// asked: where two of them name two titles, a person has to choose.
fn find(kind: Kind, tmdb: &Tmdb, held: &Ids) -> Result<Vec<(Found, Vec<String>)>, Failed> {
    let mut found: Vec<(Found, Vec<String>)> = Vec::new();
    for provider in finds_by(kind) {
        let Some(id) = held.get(provider).filter(|id| !id.is_empty()) else {
            continue;
        };
        let Some(title) = tmdb.title_by_id(kind, provider, id)? else {
            continue;
        };
        let call = format!("{provider} {id}");
        match found.iter_mut().find(|(held, _)| held.id == title.id) {
            Some((_, calls)) => calls.push(call),
            None => found.push((title, vec![call])),
        }
    }
    Ok(found)
}

/// Writes the id of TMDb that was found, and then the others.
pub(super) fn write_found(
    work: &Work,
    tmdb: &Tmdb,
    title: &Title,
    mut ids: Ids,
    found: i64,
    reason: String,
) {
    let folder = work.folder(&title.path);
    let (name, id) = (opaque_id(&title.id), found.to_string());
    if let Err(error) = write_id(work, &folder, title, TMDB, &id) {
        work.say(&format!("could not write the id of {name}: {error}"));
        return record(work, &folder, None, result::ERROR);
    }
    work.say(&format!("identified {name} as tmdb {id}, by {reason}"));
    ids.insert(TMDB.to_owned(), id);
    write_others(work, tmdb, title, ids, reason, true);
}

/// Asks TMDb for the other ids of a title, and writes those that it lacks. Where that fails, the
/// attempt is an error, or partial where the id of TMDb is new. The next day asks again.
fn write_others(
    work: &Work,
    tmdb: &Tmdb,
    title: &Title,
    mut ids: Ids,
    reason: String,
    wrote: bool,
) {
    let folder = work.folder(&title.path);
    let id = ids.get(TMDB).and_then(|id| id.parse().ok()).unwrap_or(0);
    let (others, result) = match tmdb.external_ids(work.kind, id) {
        Ok(others) => (others, result::FOUND),
        Err(error) => {
            work.say(&format!(
                "could not read the other ids of {}: {error}",
                opaque_id(&title.id)
            ));
            if !wrote {
                return record(work, &folder, None, result::ERROR);
            }
            (Ids::default(), result::PARTIAL)
        }
    };
    write_lacking(work, &folder, title, &mut ids, &others);
    record_ids(work, &folder, ids, reason, result);
}

fn record_ids(work: &Work, folder: &Path, ids: Ids, reason: String, result: &str) {
    let item = Item {
        id: ids,
        reason,
        written: work.now(),
        ..of_the_title()
    };
    record(work, folder, Some(item), result);
}

/// Writes each id that the title lacks, and adds it to `ids`. One that can't be written is for the
/// next run.
fn write_lacking(work: &Work, folder: &Path, title: &Title, ids: &mut Ids, others: &Ids) {
    for (provider, id) in others.iter().filter(|(_, id)| !id.is_empty()) {
        if has(ids, provider) {
            continue;
        }
        if let Err(error) = write_id(work, folder, title, provider, id) {
            work.say(&format!(
                "could not write the {provider} id of {}: {error}",
                opaque_id(&title.id)
            ));
            continue;
        }
        ids.insert(provider.clone(), id.clone());
    }
}

/// Writes the ids of the ledger back. Sonarr drops every id that it doesn't know when it writes a
/// `tvshow.nfo` again. An id that the title has and that differs from the ledger's is a change by a
/// person, and the ledger is then about another title.
fn restore(work: &Work, title: &Title, held: &Ids) -> bool {
    let folder = work.folder(&title.path);
    let Ok(ledger) = volume::read_ledger(&folder, FACT.name()) else {
        return false;
    };
    let Some(recorded) = ledger
        .item_at(super::SELF)
        .filter(|item| has(&item.id, TMDB))
    else {
        return false;
    };
    if held
        .iter()
        .any(|(provider, id)| recorded.id.get(provider).is_some_and(|other| other != id))
    {
        return false;
    }
    let mut ids = held.clone();
    write_lacking(work, &folder, title, &mut ids, &recorded.id);
    if !has(&ids, TMDB) {
        record(work, &folder, None, result::ERROR);
        return true;
    }
    work.say(&format!(
        "wrote back the ids of {} from its identity ledger",
        opaque_id(&title.id)
    ));
    record_ids(work, &folder, ids, recorded.reason.clone(), result::FOUND);
    true
}

/// Writes the ids of the ledger back where the `.nfo` file lost everything. A new file often has no
/// year, and a search without one can find several films. In a file that has other facts, a person
/// took the ids out because they were wrong, and the title is searched again.
pub(super) fn restore_lost(work: &Work, title: &Title) -> bool {
    let (path, _) = work.nfo_file(&work.folder(&title.path));
    let lost = match std::fs::read(path) {
        Ok(document) => nfo::holds_no_fact(&document),
        Err(error) => error.kind() == std::io::ErrorKind::NotFound,
    };
    lost && restore(work, title, &Ids::default())
}

/// Writes one id. The default mark says which id a reader takes first. TMDb's gets it where no other
/// has it, so a file of Sonarr keeps that of TheTVDB.
fn write_id(
    work: &Work,
    folder: &Path,
    title: &Title,
    provider: &str,
    id: &str,
) -> Result<(), volume::Error> {
    let (path, root) = work.nfo_file(folder);
    let marked = std::fs::read(&path).is_ok_and(|document| nfo::has_default_id(&document));
    let element = nfo::unique_id_element(provider, id, provider == TMDB && !marked);
    let place = nfo::Element::with("uniqueid", "type", provider);
    work.edit_nfo(&path, root, &title.name, |document| {
        let edited = nfo::edit_element(document, &place, &element);
        edited
            .map(Some)
            .map_err(|error| volume::Error::other(format!("editing the .nfo file: {error}")))
    })
}
