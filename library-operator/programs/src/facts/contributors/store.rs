//! The people of a library: `.contributors/` at its root, with one entry for each person.
//!
//! An entry is a folder with `contributor.yaml`, `biography.txt`, and `headshot.jpg`. The fact
//! `credits` makes the entry, and the facts about people fill it.

use std::collections::BTreeMap;
use std::path::PathBuf;
use std::sync::Arc;

use volume::{Contributor, Ids};

use super::super::Work;
use crate::catalog::identity::slug;
use crate::cells;
use crate::opaque::hashed;
use crate::providers::credited::CreditedPerson;
use crate::providers::tmdb::{self, Tmdb};

/// The folder of all people, relative to the root.
pub(super) const STORE: &str = volume::names::CONTRIBUTORS;

pub(super) const FILE: &str = "contributor.yaml";
pub(super) const BIOGRAPHY: &str = "biography.txt";
pub(super) const HEADSHOT: &str = "headshot.jpg";

pub(super) const TMDB: &str = "tmdb";
pub(super) const IMDB: &str = "imdb";

/// The ids that say who a person is, the best first.
pub(super) const SCHEMES: [&str; 2] = [TMDB, IMDB];

/// How many merges a lookup follows. An entry that a merge kept can be removed by a later one. A
/// file that a person edited can make a circle.
const MERGES: usize = 8;

/// An entry as a log line names it. The path is the name of the person.
pub(super) fn named(path: &str) -> String {
    format!("entry {}", hashed(path))
}

fn file_of(work: &Work, path: &str) -> PathBuf {
    work.root.join(path).join(FILE)
}

/// The entry of a credited person, relative to the root. It is made where there is none. An empty
/// text is a person without one: the store could not be read or written, and the credit then has
/// only the name.
pub fn path_of(work: &Arc<Work>, person: &CreditedPerson) -> String {
    let mut person = person.clone();
    if let Some(path) = with_an_id(work, &person.ids) {
        return path;
    }
    // A credit of IMDb has no id of TMDb, and nearly all entries have one.
    if let Some(found) = tmdb_id(work, &person.ids) {
        person.ids.insert(TMDB.to_owned(), found.clone());
        if let Some(path) = with_an_id(work, &BTreeMap::from([(TMDB.to_owned(), found)])) {
            return path;
        }
    }
    let (path, problem) = by_name(work, &person);
    if let Some(error) = problem {
        work.say(&format!(
            "could not write the entry of the person {}: {error}",
            hashed(&person.name)
        ));
    }
    path
}

/// The name of the person with an id, or none without an entry.
pub fn name_of(work: &Work, scheme: &str, id: &str) -> Option<String> {
    let path = with_an_id(work, &BTreeMap::from([(scheme.to_owned(), id.to_owned())]))?;
    let (held, _) = volume::read_contributor(&file_of(work, &path)).ok()??;
    Some(held.name.trim().to_owned()).filter(|name| !name.is_empty())
}

/// The entry at a path, or the one that a merge put in its place. None where the volume has
/// neither: the row of the catalog is then older than the volume.
pub fn entry_that_stays(work: &Work, path: &str) -> Option<String> {
    let mut path = path.to_owned();
    for _ in 0..MERGES {
        let (held, _) = volume::read_contributor(&file_of(work, &path)).ok()??;
        if held.merged_into.is_empty() {
            return Some(path);
        }
        path = held.merged_into;
    }
    None
}

/// The entries with an id, the shortest path first. Of two entries of one person, the longer path
/// has an id at its end.
pub(super) fn paths_with(work: &Work, scheme: &str, id: &str) -> Result<Vec<String>, String> {
    let query = "SELECT path FROM contributor_ids WHERE library = ? AND scheme = ? AND id = ? \
                 ORDER BY length(path), path";
    work.texts(
        query,
        cells![work.library.clone(), scheme.to_owned(), id.to_owned()],
    )
}

/// The entry that has one of the ids, where the catalog knows one.
fn with_an_id(work: &Work, ids: &BTreeMap<String, String>) -> Option<String> {
    let others = ids
        .keys()
        .map(String::as_str)
        .filter(|scheme| !SCHEMES.contains(scheme));
    for scheme in SCHEMES.into_iter().chain(others) {
        let Some(id) = ids.get(scheme).filter(|id| !id.is_empty()) else {
            continue;
        };
        let paths = match paths_with(work, scheme, id) {
            Ok(paths) => paths,
            Err(error) => {
                work.say(&format!(
                    "could not read the entries of {scheme} {id}: {error}"
                ));
                return None;
            }
        };
        if let Some(path) = paths.iter().find_map(|path| entry_that_stays(work, path)) {
            return Some(path);
        }
    }
    None
}

/// The account of TMDb that finds people by their id of IMDb, where the sources have one.
struct Finder(Option<Tmdb>);

fn tmdb_id(work: &Work, ids: &Ids) -> Option<String> {
    let imdb = ids.get(IMDB).filter(|id| !id.is_empty())?;
    if ids.get(TMDB).is_some_and(|id| !id.is_empty()) {
        return None;
    }
    let finder = work.kept(|| {
        let account = work.accounts(&work.sources(), &[&tmdb::BLOCK]).pop();
        Finder(account.map(|account| Tmdb::new(&work.access, &account)))
    });
    match finder.0.as_ref()?.person_by_imdb(imdb) {
        Ok(found) => found,
        Err(error) => {
            work.say(&format!("could not find the TMDb id of {imdb}: {error}"));
            None
        }
    }
}

/// The entry under the name of a person. The first person with a name has the plain one, and the
/// second has an id at its end. A problem comes with the path that could not be written.
fn by_name(work: &Work, person: &CreditedPerson) -> (String, Option<volume::Error>) {
    let (name, mark) = (slug_of(&person.name, &person.ids), id_mark(&person.ids));
    let mut candidates = vec![name.clone()];
    if !mark.is_empty() && mark != name {
        candidates.push(format!("{name}-{mark}"));
    }
    for path in candidates.iter().filter_map(|slug| directory(slug)) {
        let held = match volume::read_contributor(&file_of(work, &path)) {
            Ok(held) => held,
            Err(error) => return (String::new(), Some(error)),
        };
        let Some((held, _)) = held else {
            let entry = Contributor {
                name: person.name.clone(),
                ids: person.ids.clone(),
                ..Contributor::default()
            };
            let made =
                work.volume
                    .create_into(&work.root.join(&path), FILE, entry.to_yaml().as_bytes());
            if let Err(error) = made {
                return (path, Some(error));
            }
            work.write_person(&path);
            return (path, None);
        };
        if !held.merged_into.is_empty() {
            match entry_that_stays(work, &path) {
                Some(stays) => return (stays, None),
                None => continue,
            }
        }
        if is_person(&held, &person.ids) {
            return (path, None);
        }
    }
    (String::new(), None)
}

/// Whether an entry is the person with these ids. An entry without an id to compare is the same
/// person: nothing tells the two apart.
fn is_person(held: &Contributor, ids: &Ids) -> bool {
    let of = |ids: &Ids, scheme| ids.get(scheme).filter(|id| !id.is_empty()).cloned();
    let both = SCHEMES
        .iter()
        .find_map(|scheme| Some((of(&held.ids, *scheme)?, of(ids, *scheme)?)));
    both.is_none_or(|(held, other)| held == other)
}

/// The name of a person's folder. A name without a letter that an address can have is the id.
pub(super) fn slug_of(name: &str, ids: &Ids) -> String {
    let slug = slug(name, 0);
    if slug.is_empty() { id_mark(ids) } else { slug }
}

/// What tells two people with one name apart, such as `tmdb-31`.
fn id_mark(ids: &Ids) -> String {
    let id = |scheme: &&str| {
        ids.get(*scheme)
            .filter(|id| !id.is_empty())
            .map(|id| format!("{scheme}-{id}"))
    };
    SCHEMES.iter().find_map(id).unwrap_or_default()
}

/// The path of an entry. The folder above it is the first two letters, so none of them has more
/// than about a thousand people.
fn directory(slug: &str) -> Option<String> {
    let bucket: String = slug.chars().take(2).collect();
    (!slug.is_empty()).then(|| format!("{STORE}/{bucket}/{slug}"))
}

#[cfg(test)]
mod tests;
