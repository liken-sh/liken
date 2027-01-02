//! What a walk changed. The id of a title can change in a Job, because a folder has an id of its own
//! until a provider knows the title. So a change is one of a file, whose key is its path, and the
//! ids come from the catalog after all of the phases.

use std::collections::{BTreeMap, BTreeSet};

use serde_json::value::RawValue;

use crate::catalog::Catalog;
use crate::notes::{self, ROWS, SCOPE, VIDEOS, Video};
use crate::phases::Board;

pub(super) const NO_NOTE: &str = "the scan noted no videos before the walk";

/// What the document says of a file that the walk changed.
pub(super) const ADDED: &str = "added";
pub(super) const REPLACED: &str = "replaced";
/// What it says of a film or an episode that kept each of its videos and got one more.
const VERSION_ADDED: &str = "version-added";

/// The videos of the library before the walk and after it.
pub(super) struct Changes {
    before: BTreeMap<String, Video>,
    after: BTreeMap<String, Video>,
    /// The rows of some videos before the walk, as text. Only those that are gone are read.
    rows: BTreeMap<String, Box<RawValue>>,
    /// Whether the walk read the whole library, as the walk says it.
    scope: Option<String>,
}

impl Changes {
    pub fn read(board: &Board, catalog: &Catalog, library: &str) -> Result<Self, String> {
        Ok(Self {
            before: notes::read(board, VIDEOS)?.ok_or(NO_NOTE)?,
            rows: notes::read(board, ROWS)?.unwrap_or_default(),
            after: notes::videos(catalog, library)
                .map_err(|error| format!("reading the videos after the walk: {error}"))?,
            scope: board
                .read_note(SCOPE)
                .ok()
                .flatten()
                .map(|scope| String::from_utf8_lossy(&scope).into_owned()),
        })
    }

    pub fn by_item(&self) -> ByItem<'_> {
        let change = |(path, now): (&'_ String, &Video)| match self.before.get(path) {
            None => Some(ADDED),
            Some(before) if (before.size, before.modified) != (now.size, now.modified) => {
                Some(REPLACED)
            }
            Some(_) => None,
        };
        ByItem {
            files: self
                .after
                .iter()
                .filter_map(|video| Some((video.0.as_str(), change(video)?)))
                .collect(),
            before: paths_of_items(&self.before),
            after: paths_of_items(&self.after),
            all: self,
        }
    }
}

type Paths<'a> = BTreeMap<&'a str, Vec<&'a str>>;

fn paths_of_items(videos: &BTreeMap<String, Video>) -> Paths<'_> {
    let mut paths = Paths::new();
    for (path, video) in videos {
        for item in &video.items {
            paths.entry(item).or_default().push(path);
        }
    }
    paths
}

/// The changes, by the film or the episode that has the videos.
pub(super) struct ByItem<'a> {
    all: &'a Changes,
    /// The change of each video that came, by its path. A video that is gone is not one of them.
    pub files: BTreeMap<&'a str, &'static str>,
    before: Paths<'a>,
    after: Paths<'a>,
}

impl<'a> ByItem<'a> {
    pub fn scope(&self) -> Option<&str> {
        self.all.scope.as_deref().filter(|scope| !scope.is_empty())
    }

    /// The items of the videos that came, each once.
    pub fn items(&self) -> BTreeSet<&'a str> {
        let all = self.all;
        let of = |path: &&'a str| all.after.get(*path);
        let videos = self.files.keys().filter_map(of);
        videos
            .flat_map(|video| video.items.iter().map(String::as_str))
            .collect()
    }

    /// The videos that an item had before the walk. The names are the ids that it can have had then.
    /// A video that it has now and that was there before is one too.
    pub fn had(&self, item: &str, names: &[String]) -> BTreeSet<&'a str> {
        let named = names
            .iter()
            .filter_map(|name| self.before.get(name.as_str()));
        let now = self.after.get(item).into_iter().flatten();
        let now = now.filter(|path| self.all.before.contains_key(**path));
        named.flatten().chain(now).copied().collect()
    }

    /// The change of an item, and the videos that the walk took away from it.
    pub fn of(&self, item: &str, names: &[String]) -> (&'static str, Vec<&'a str>) {
        let had = self.had(item, names);
        if had.is_empty() {
            return (ADDED, Vec::new());
        }
        let now = self.after.get(item).map_or(&[][..], Vec::as_slice);
        let is_gone = |path: &&str| !now.contains(path) || self.files.get(path) == Some(&REPLACED);
        let gone: Vec<&str> = had.into_iter().filter(is_gone).collect();
        let change = if gone.is_empty() {
            VERSION_ADDED
        } else {
            REPLACED
        };
        (change, gone)
    }

    /// A video as it was before the walk, and its rows where the walk kept them.
    pub fn before(&self, path: &str) -> (Option<&'a RawValue>, Video) {
        let (rows, videos) = (&self.all.rows, &self.all.before);
        let rows = rows.get(path).map(|rows| &**rows);
        (rows, videos.get(path).cloned().unwrap_or_default())
    }
}
