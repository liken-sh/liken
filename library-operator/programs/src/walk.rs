//! The walk of a library: every folder of its volume, as rows of the catalog. It only reads the
//! volume, because the operator mounts it read-only.

pub mod classes;
mod dialogue;
pub mod franchises;
mod full;
mod ledgers;
pub mod listing;
mod movies;
pub mod names;
mod people;
pub mod pictures;
mod pool;
mod probes;
mod reading;
mod rescan;
mod rows;
pub mod seasons;
pub mod series;
pub mod sets;
mod settle;
mod titles;
mod tree;

use std::collections::BTreeSet;
use std::path::{Component, Path, PathBuf};
use std::time::SystemTime;

use volume::Kind;

pub use full::{Unfinished, Walked, full, full_of_franchises};
pub use rescan::{Rescanned, rescan};
pub use rows::{Reopened, Replaced, Rows};

use crate::environment::Environment;
use crate::opaque::{LIBRARY_MOUNT, opaque_path};
use crate::themes::subgenres::{self, Subgenre};

/// The folders that a Job rescans: a JSON list, and the one folder of a Job with one.
const PATHS_VARIABLE: &str = "SCAN_PATHS";
const PATH_VARIABLE: &str = "SCAN_PATH";

/// What a reader of one folder has to know of the library.
#[derive(Clone, Debug)]
pub struct Folders {
    pub root: PathBuf,
    /// The namespace and the name, as `house/films`.
    pub library: String,
    pub kind: Kind,
    /// The names of folders that the Library leaves out.
    pub ignore: BTreeSet<String>,
    /// The languages that the dialogue fact looks for, and none where it is off.
    pub dialogue_languages: Vec<String>,
    /// Every read of a folder scores its titles. A read without the list would take the rows of each
    /// strip away.
    pub subgenres: Vec<Subgenre>,
    /// Whether the read also finds the outputs of videos that are gone, and the temporary files of
    /// writers that stopped. Only the walk of a whole library does.
    pub sweeps: bool,
    /// The time from which the age of a temporary file counts. A time that is long ago only keeps
    /// more of them.
    pub now: SystemTime,
}

impl Folders {
    /// The library that the environment of the container names.
    pub fn of_the_container(environment: &Environment) -> Result<Self, String> {
        let kind = environment.required("LIBRARY_KIND", "the kind of the Library")?;
        let root = match environment.text("LIBRARY_ROOT") {
            "" => "/",
            root => root,
        };
        let below = Path::new(root)
            .components()
            .filter(|part| matches!(part, Component::Normal(_)));
        Ok(Self {
            root: [Component::RootDir]
                .into_iter()
                .chain(Path::new(LIBRARY_MOUNT).components().skip(1))
                .chain(below)
                .collect(),
            library: format!(
                "{}/{}",
                environment.text("LIBRARY_NAMESPACE"),
                environment.text("LIBRARY_NAME")
            ),
            kind: Kind::named(kind)
                .ok_or_else(|| format!("no walk reads a Library of the kind {kind}"))?,
            ignore: environment
                .json_names("LIBRARY_IGNORE")
                .into_iter()
                .collect(),
            dialogue_languages: environment.names("LIBRARY_DIALOGUE_LANGUAGES"),
            subgenres: subgenres::of_the_container(environment)?,
            sweeps: false,
            now: SystemTime::now(),
        })
    }

    /// The path of something below the root, as the catalog has it.
    pub fn relative(&self, path: &Path) -> String {
        listing::relative(&self.root, path)
    }

    /// What a log line says in place of a path on the volume, which has a title.
    pub fn opaque(&self, path: &Path) -> String {
        opaque_path(&self.root.to_string_lossy(), &path.to_string_lossy())
    }

    /// Whether the walk leaves a folder of this name out.
    fn skips(&self, name: &str) -> bool {
        volume::names::skip_name(name) || self.ignore.contains(name)
    }
}

/// The folders that the Job was asked to read. None is the whole library, and so is a list that this
/// program can't read, because a walk of everything has every folder in it.
pub fn asked_folders(environment: &Environment) -> Vec<String> {
    match (
        environment.text(PATHS_VARIABLE),
        environment.text(PATH_VARIABLE),
    ) {
        ("", "") => Vec::new(),
        ("", one) => vec![one.to_owned()],
        (list, _) => serde_json::from_str(list).unwrap_or_default(),
    }
}

/// Finds a path that somebody named on the volume. A relative one is below the root. An absolute one
/// is of a media server, which has the same volume somewhere else, so it is the longest end of it
/// that is below the root.
///
/// The path comes over HTTP, so one that leads out of the root is refused.
pub fn on_the_volume(root: &Path, path: &str) -> Option<PathBuf> {
    let path = Path::new(path.trim());
    let mut parts = Vec::new();
    for part in path.components() {
        match part {
            Component::Normal(name) => parts.push(name),
            Component::ParentDir if parts.pop().is_none() && !path.is_absolute() => return None,
            _ => {}
        }
    }
    let end = |from: usize| root.join(parts[from..].iter().collect::<PathBuf>());
    if path.is_absolute() {
        (0..parts.len()).map(end).find(|found| found.exists())
    } else {
        Some(end(0)).filter(|found| !path.as_os_str().is_empty() && found.exists())
    }
}

#[cfg(test)]
pub(crate) mod tests;
