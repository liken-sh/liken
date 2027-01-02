//! The classes of Wikidata, which a container reads once, and a copy of them for the runs of a
//! week.

use std::collections::BTreeMap;
use std::path::PathBuf;
use std::sync::OnceLock;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use volume::Time;

use crate::catalog::days::time_of;
use crate::facts::Work;
use crate::opaque::hexadecimal;
use crate::providers::Account;
use crate::providers::wikidata::{CLASSES, Members, Wikidata, classes_query};

/// The directory of the copy. A container without one asks each time.
const CACHE_VARIABLE: &str = "WIKIDATA_CACHE";
const COPY: &str = "classes.json";

/// How long a copy answers. The service says nothing about the age of its data, and a class changes
/// by a few films in a week.
const COPY_STANDS: Duration = Duration::from_secs(7 * 24 * 60 * 60);

#[derive(Default, Deserialize, Serialize)]
#[serde(default)]
struct Copy {
    /// The hash of the query that it answers.
    query: String,
    asked: String,
    members: Members,
}

/// The tags of every title, by its id on IMDb.
pub(super) struct Classes {
    wikidata: Wikidata,
    tags: OnceLock<Result<BTreeMap<String, Vec<&'static str>>, String>>,
}

impl Classes {
    pub(super) fn new(work: &Work, account: &Account) -> Self {
        Self {
            wikidata: Wikidata::new(&work.access, account),
            tags: OnceLock::new(),
        }
    }

    /// The tags of one title, or why the classes could not be read. Wikidata is asked once for a
    /// container, whatever it answers.
    pub(super) fn tags_of(&self, work: &Work, imdb: &str) -> Result<Vec<String>, String> {
        let tags = self.tags.get_or_init(|| {
            let members = self.members(work).inspect_err(|error| {
                work.say(&format!(
                    "could not read the classes of Wikidata, so this run asks no more about them: {error}"
                ));
            })?;
            let mut tags: BTreeMap<String, Vec<&'static str>> = BTreeMap::new();
            for (class, tag) in CLASSES {
                for id in members.get(class).into_iter().flatten() {
                    tags.entry(id.clone()).or_default().push(tag);
                }
            }
            Ok(tags)
        });
        let tags = tags.as_ref().map_err(Clone::clone)?;
        Ok(tags
            .get(imdb)
            .into_iter()
            .flatten()
            .map(ToString::to_string)
            .collect())
    }

    /// The members from the copy, or from Wikidata where the copy is old or answers another query.
    /// An old copy is better than nothing when Wikidata doesn't answer.
    fn members(&self, work: &Work) -> Result<Members, String> {
        let query = hexadecimal(&Sha256::digest(classes_query().as_bytes())[..8]);
        let now = work.clock.now();
        let held = read_copy(work);
        if let Some(copy) = &held {
            // A copy from the future comes from a machine with a wrong clock, and has no age.
            let age = time_of(&copy.asked).and_then(|asked| now.duration_since(asked).ok());
            if copy.query == query && age.is_some_and(|age| age < COPY_STANDS) {
                return Ok(copy.members.clone());
            }
        }
        let mut members = match (self.wikidata.classes(), &held) {
            (Ok(members), _) => members,
            (Err(error), Some(copy)) => {
                let day = copy.asked.split('T').next().unwrap_or_default();
                work.say(&format!(
                    "could not ask Wikidata for its classes, so this run uses the copy of {day}: {error}"
                ));
                return Ok(copy.members.clone());
            }
            (Err(error), None) => return Err(error.to_string()),
        };
        if let Some(copy) = held {
            keep(work, &mut members, copy.members);
        }
        write_copy(
            work,
            &Copy {
                query,
                asked: Time::from(now).to_string(),
                members: members.clone(),
            },
        );
        Ok(members)
    }
}

/// Fills each class without a member from the copy. No class loses all its films in a week, so an
/// empty one is a fault of the service, or an edit that somebody will repair.
fn keep(work: &Work, members: &mut Members, mut held: Members) {
    for (class, tag) in CLASSES {
        let empty = members.get(class).is_none_or(Vec::is_empty);
        if let Some(before) = held
            .remove(class)
            .filter(|before| empty && !before.is_empty())
        {
            members.insert(class.to_owned(), before);
            work.say(&format!(
                "the answer of Wikidata has no member for {class} ({tag}), so this run keeps the copy's"
            ));
        }
    }
}

fn copy_of(work: &Work) -> Option<PathBuf> {
    let cache = work
        .environment
        .given(CACHE_VARIABLE)
        .filter(|cache| !cache.is_empty())?;
    Some(PathBuf::from(cache).join(COPY))
}

fn read_copy(work: &Work) -> Option<Copy> {
    let bytes = std::fs::read(copy_of(work)?).ok()?;
    serde_json::from_slice(&bytes)
        .ok()
        .filter(|copy: &Copy| !copy.members.is_empty())
}

/// A cache that takes no write costs the next run one request.
fn write_copy(work: &Work, copy: &Copy) {
    let Some(path) = copy_of(work) else { return };
    let written = serde_json::to_vec(copy)
        .map_err(|error| error.to_string())
        .and_then(|bytes| {
            work.volume
                .write(&path, &bytes)
                .map_err(|error| error.to_string())
        });
    if let Err(error) = written {
        work.say(&format!(
            "could not keep a copy of the classes of Wikidata: {error}"
        ));
    }
}
