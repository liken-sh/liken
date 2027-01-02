//! The fact `contributor.merge`: two or more entries that have one id become one.
//!
//! It runs after the ids. The entry that stays gets every id, and each removed one keeps a
//! `contributor.yaml` that names it. The fact `credits` moves the credits, and then the removed
//! entry is deleted.

use std::collections::{BTreeMap, BTreeSet, VecDeque};
use std::path::{Path, PathBuf};

use volume::ledger::{Attempt, Item};
use volume::{Contributor, Ids, content_hash, read_contributor};

use super::Work;
use super::ids::edited;
use super::store::{BIOGRAPHY, FILE, HEADSHOT, named, paths_with, slug_of};
use crate::catalog::fact::{Fact, result};
use crate::catalog::people::{
    CONTRIBUTOR_ALIASES, CONTRIBUTOR_IDS, CONTRIBUTOR_MERGES, CONTRIBUTORS, ContributorMergeRow,
    id_rows,
};
use crate::catalog::table::{Statement, rows_of};
use crate::cells;
use crate::facts::columns;
use crate::facts::work::SELF;

const FACT: Fact = Fact::ContributorMerge;

/// One entry, as the volume has it.
struct Entry {
    path: String,
    folder: PathBuf,
    file: Contributor,
    bytes: Vec<u8>,
}

/// What an entry of the gap is.
enum Found {
    /// The entries that share an id with it, and itself.
    Group(Vec<Entry>),
    /// An entry that a merge removed.
    Removed,
}

#[derive(Default)]
struct Counts {
    merged: usize,
    edited: usize,
    conflicts: usize,
    deleted: usize,
}

pub(super) fn run(work: &Work) -> Result<(), String> {
    let mut counts = Counts::default();
    let mut done = BTreeSet::new();
    for path in work.gap(FACT)? {
        work.ending.check()?;
        if done.contains(&path) || !work.in_scope(&path) {
            continue;
        }
        match found(work, &path)? {
            Found::Removed => counts.deleted += usize::from(delete(work, &path)),
            Found::Group(group) => {
                done.extend(group.iter().map(|entry| entry.path.clone()));
                if group.len() > 1 {
                    merge(work, &group, &mut counts);
                }
            }
        }
        done.insert(path);
    }
    work.say(&format!(
        "merged {} groups of entries that hold one id, left {} entries a person edited, \
         found {} groups with two ids in one scheme, and deleted {} merged entries",
        counts.merged, counts.edited, counts.conflicts, counts.deleted
    ));
    Ok(())
}

/// Every entry that shares an id with the first one, also through another entry. The catalog says
/// which entries have an id, and the volume which ids each of them has now.
fn found(work: &Work, first: &str) -> Result<Found, String> {
    let mut group = Vec::new();
    let mut waiting = VecDeque::from([first.to_owned()]);
    let mut seen = BTreeSet::from([first.to_owned()]);
    while let Some(path) = waiting.pop_front() {
        let folder = work.root.join(&path);
        let (file, bytes) = match read_contributor(&folder.join(FILE)) {
            Ok(Some(held)) => held,
            Ok(None) => continue,
            Err(error) => {
                work.say(&format!("could not read {}: {error}", named(&path)));
                record(work, &folder, result::ERROR, "");
                continue;
            }
        };
        if !file.merged_into.is_empty() {
            if path == first {
                return Ok(Found::Removed);
            }
            continue;
        }
        for (scheme, id) in file.ids.iter() {
            let others = paths_with(work, scheme, id)
                .map_err(|error| format!("reading the entries of {scheme} {id}: {error}"))?;
            waiting.extend(
                others
                    .into_iter()
                    .filter(|other| seen.insert(other.clone())),
            );
        }
        group.push(Entry {
            path,
            folder,
            file,
            bytes,
        });
    }
    // The reason in a ledger then names the entries in the same order in every run.
    group.sort_by(|one, other| one.path.cmp(&other.path));
    Ok(Found::Group(group))
}

fn merge(work: &Work, group: &[Entry], counts: &mut Counts) {
    for entry in group {
        match edited(&entry.folder, &entry.bytes) {
            Ok(false) => {}
            Ok(true) => {
                leave(
                    work,
                    group,
                    result::HELD,
                    &format!("a person edited {}/{FILE}", entry.path),
                );
                counts.edited += group.len();
                return;
            }
            Err(error) => {
                work.say(&format!(
                    "could not read the ledger of {}: {error}",
                    named(&entry.path)
                ));
                record_all(work, group, result::ERROR, "");
                return;
            }
        }
    }
    let ids = match joined_ids(group) {
        Ok(ids) => ids,
        Err(conflict) => {
            leave(work, group, result::CONFLICT, &conflict);
            counts.conflicts += 1;
            return;
        }
    };
    let Some(stays) = entry_to_keep(group) else {
        return;
    };
    let removed: Vec<&Entry> = group
        .iter()
        .filter(|entry| entry.path != stays.path)
        .collect();
    if let Err(error) = write(work, stays, &removed, ids) {
        work.say(&format!(
            "could not merge {} into {}: {error}",
            all_named(group),
            named(&stays.path)
        ));
        record_all(work, group, result::ERROR, "");
        return;
    }
    // The next walk writes the same rows, so the merge stands without them.
    if let Err(error) = write_rows(work, stays, &removed) {
        work.say(&format!(
            "could not write the rows of the merge into {}: {error}",
            named(&stays.path)
        ));
    }
    work.say(&format!(
        "merged {} into {}",
        all_named(group),
        named(&stays.path)
    ));
    record(work, &stays.folder, result::FOUND, "");
    counts.merged += 1;
    counts.deleted += removed
        .iter()
        .filter(|entry| delete(work, &entry.path))
        .count();
}

/// Leaves a group for a person, with the reason in the ledger of each entry. The log has the
/// entries of the reason by their hashes, the longest path first, because one path can start
/// another.
fn leave(work: &Work, group: &[Entry], result: &str, reason: &str) {
    let mut paths: Vec<&str> = group.iter().map(|entry| entry.path.as_str()).collect();
    paths.sort_by_key(|path| std::cmp::Reverse(path.len()));
    let said = paths.iter().fold(reason.to_owned(), |reason, path| {
        reason.replace(path, &named(path))
    });
    work.say(&format!(
        "left the entries {}, because {said}",
        all_named(group)
    ));
    record_all(work, group, result, reason);
}

fn all_named(group: &[Entry]) -> String {
    group
        .iter()
        .map(|entry| named(&entry.path))
        .collect::<Vec<_>>()
        .join(", ")
}

/// Every id of the group, or why it can't be one person: two entries with two ids of one database.
fn joined_ids(group: &[Entry]) -> Result<Ids, String> {
    let mut ids = Ids::default();
    let mut holders: BTreeMap<&str, &str> = BTreeMap::new();
    for entry in group {
        for (scheme, id) in entry.file.ids.iter().filter(|(_, id)| !id.is_empty()) {
            if let (Some(held), Some(holder)) = (ids.get(scheme), holders.get(scheme.as_str()))
                && held != id
            {
                return Err(format!(
                    "{holder} holds {scheme} {held} and {} holds {scheme} {id}",
                    entry.path
                ));
            }
            ids.insert(scheme.clone(), id.clone());
            holders.insert(scheme, &entry.path);
        }
    }
    Ok(ids)
}

/// The entry at the plain name of the person, then the one with the most ids, then the first path.
fn entry_to_keep(group: &[Entry]) -> Option<&Entry> {
    group.iter().min_by_key(|entry| {
        let name = entry.path.rsplit('/').next().unwrap_or_default();
        let plain = name == slug_of(&entry.file.name, &entry.file.ids);
        (
            !plain,
            std::cmp::Reverse(entry.file.ids.len()),
            entry.path.as_str(),
        )
    })
}

/// Writes the files of a merge. The entry that stays gets each date and file that it lacks. The
/// ledger of each entry gets the hash of what was written, so that the fact about the ids doesn't
/// take the merge for an edit by a person.
fn write(work: &Work, stays: &Entry, removed: &[&Entry], ids: Ids) -> Result<(), volume::Error> {
    let mut filled = stays.file.clone();
    filled.ids = ids;
    let mut others: Vec<&&Entry> = removed.iter().collect();
    others.sort_by(|one, other| one.path.cmp(&other.path));
    for entry in others {
        if filled.born.is_empty() {
            filled.born.clone_from(&entry.file.born);
        }
        if filled.died.is_empty() {
            filled.died.clone_from(&entry.file.died);
            filled.died_found.clone_from(&entry.file.died_found);
        }
    }
    write_entry(work, stays, &filled)?;
    for entry in removed {
        for name in [BIOGRAPHY, HEADSHOT] {
            let from = entry.folder.join(name);
            if exists(&from)? {
                work.volume
                    .move_contributor_file(&from, &stays.folder.join(name))?;
            }
        }
        let record = Contributor {
            merged_into: stays.path.clone(),
            ..Contributor::default()
        };
        write_entry(work, entry, &record)?;
    }
    Ok(())
}

fn exists(path: &Path) -> Result<bool, volume::Error> {
    path.try_exists().map_err(|source| volume::Error::Io {
        path: path.to_owned(),
        source,
    })
}

fn write_entry(work: &Work, entry: &Entry, file: &Contributor) -> Result<(), volume::Error> {
    let bytes = file.to_yaml().into_bytes();
    if bytes != entry.bytes {
        work.volume.write(&entry.folder.join(FILE), &bytes)?;
    }
    work.volume
        .update_ledger(&entry.folder, Fact::ContributorIds.name(), |ledger| {
            let mut item = ledger.item_at(SELF).cloned().unwrap_or_default();
            item.path = SELF.to_owned();
            item.wrote = content_hash(&bytes);
            ledger.note_item(item);
        })
}

/// Writes the rows of a merge. The ids of the removed entries go before the entry that stays writes
/// its own, so each name of the group leads to that entry.
fn write_rows(work: &Work, stays: &Entry, removed: &[&Entry]) -> Result<(), String> {
    let library = &work.library;
    let record = |entry: &&Entry| ContributorMergeRow {
        path: entry.path.clone(),
        merged_into: stays.path.clone(),
    };
    let records = rows_of(library, &removed.iter().map(record).collect::<Vec<_>>());
    let held = work.folders.contributor(&stays.folder);
    work.mark(&[records.clone(), id_rows(library, &held.contributor_ids)].concat())?;
    let of_each = |sql: String| {
        removed.iter().map(move |entry| {
            Statement::new(sql.clone(), cells![library.clone(), entry.path.clone()])
        })
    };
    let aliases = format!(
        "DELETE FROM {} WHERE library = ? AND path = ?",
        CONTRIBUTOR_ALIASES.name
    );
    let statements: Vec<Statement> = of_each(aliases)
        .chain(of_each(CONTRIBUTOR_IDS.delete(1)))
        .chain(of_each(CONTRIBUTORS.delete(1)))
        .chain(records.iter().cloned().map(Statement::from))
        .chain(columns::owned(Fact::ContributorIds, work.kind, library, &held).statements)
        .collect();
    work.catalog
        .apply(&statements)
        .map(drop)
        .map_err(|error| error.to_string())
}

/// Deletes a removed entry, once no credit names it, and says whether it is gone.
fn delete(work: &Work, path: &str) -> bool {
    let key = cells![work.library.clone(), path.to_owned()];
    match work.catalog.count(
        "SELECT count(*) FROM credits WHERE library = ? AND contributor = ?",
        &key,
    ) {
        Ok(0) => {}
        Ok(_) => return false,
        Err(error) => {
            work.say(&format!(
                "could not read the credits of {}: {error}",
                named(path)
            ));
            return false;
        }
    }
    let folder = work.root.join(path);
    if let Err(error) = work.volume.remove_merged_entry(&folder) {
        work.say(&format!(
            "could not delete the merged {}: {error}",
            named(path)
        ));
        record(work, &folder, result::ERROR, "");
        return false;
    }
    if let Err(error) = work
        .catalog
        .apply(&[Statement::new(CONTRIBUTOR_MERGES.delete(1), key)])
    {
        work.say(&format!(
            "could not delete the merge record of {}: {error}",
            named(path)
        ));
    }
    true
}

fn record_all(work: &Work, group: &[Entry], result: &str, reason: &str) {
    for entry in group {
        record(work, &entry.folder, result, reason);
    }
}

/// Notes an attempt at one entry, with the reason where the merge left it.
fn record(work: &Work, folder: &Path, result: &str, reason: &str) {
    work.count(FACT, result);
    let at = work.now();
    let noted = work.volume.update_ledger(folder, FACT.name(), |ledger| {
        ledger.items.clear();
        if !reason.is_empty() {
            ledger.note_item(Item {
                path: SELF.to_owned(),
                reason: reason.to_owned(),
                ..Item::default()
            });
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
            FACT.name(),
            work.named(folder)
        ));
    }
    work.write_rows(FACT, folder, false);
}
