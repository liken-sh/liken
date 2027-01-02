//! The removes. Each takes one kind of name and refuses every other one.

use std::fs;
use std::io::ErrorKind;
use std::path::Path;
use std::time::SystemTime;

use super::{Volume, check_mark, directory_of};
use crate::contributor::read_contributor;
use crate::error::{At, Error};
use crate::names::{self, CONTRIBUTORS, LIKEN, TEMPORARY_MARK, TITLES, TRICKPLAY};
use crate::{orphans, partials};

// The list of tiles that earlier versions wrote.
const TRICKPLAY_MAP: &str = "tiles.vtt";
const DATASET_COPY: &str = ".tsv.gz";
// The files of a person, beside the one with their facts.
const CONTRIBUTOR: &str = "contributor.yaml";
const CONTRIBUTOR_FILES: [&str; 2] = ["biography.txt", "headshot.jpg"];

impl Volume {
    /// Removes a file with the mark of [`Volume::temporary`].
    pub fn remove_temporary(&self, path: &Path) -> Result<(), Error> {
        check_mark("remove", path)?;
        remove_one(path)
    }

    /// Removes a directory with the mark of [`Volume::temporary`], and all that is
    /// in it. It is no error when there is none.
    pub fn remove_temporary_tree(&self, path: &Path) -> Result<(), Error> {
        check_mark("remove", path)?;
        remove_all(path)
    }

    /// Removes the partial file of a tool that ran in this pod. The host in its
    /// name says so, because no other pod has that host name.
    pub fn remove_tool_partial(&self, path: &Path, host: &str) -> Result<(), Error> {
        if !names::is_partial_of_host(&names::base(path), host) {
            let why = format!("it is no partial file of the host {host:?}");
            return Err(Error::refused("remove", path, why));
        }
        remove_one(path)
    }

    /// Removes a partial file in `.liken` that nobody changed for a day, and says
    /// whether it did. [`partials::stale_partials`] finds them.
    pub fn remove_stale_partial(&self, path: &Path, now: SystemTime) -> Result<bool, Error> {
        if !names::is_partial(&names::base(path)) || !partials::is_under_liken(directory_of(path)) {
            let why = format!("it is no partial file in a {LIKEN} directory");
            return Err(Error::refused("remove", path, why));
        }
        let found = fs::symlink_metadata(path).at(path)?;
        if !found.is_file() || !partials::is_stale(&found, now) {
            return Ok(false);
        }
        remove_one(path).map(|()| true)
    }

    /// Removes a temporary file or directory beside the media that a stopped
    /// writer left, and says whether it did. [`orphans::sweep_title`] finds them.
    pub fn remove_stale_temporary(&self, path: &Path, now: SystemTime) -> Result<bool, Error> {
        check_mark("remove", path)?;
        if names::parts(path).iter().any(|part| part == LIKEN) {
            let why = format!("it is in a {LIKEN} directory");
            return Err(Error::refused("remove", path, why));
        }
        let found = fs::symlink_metadata(path).at(path)?;
        if found.is_symlink() || !orphans::temporary_is_stale(path, now) {
            return Ok(false);
        }
        // A worker that stopped between its two renames leaves these as the only
        // tiles of a video.
        if let Some(tiles) = orphans::tiles_set_aside(path)
            && !tiles.is_dir()
            && !orphans::no_video_for(&tiles)?
        {
            return Ok(false);
        }
        remove_all(path).map(|()| true)
    }

    /// Removes an old copy of a dataset file of IMDb from the cache.
    pub fn remove_dataset_copy(&self, path: &Path) -> Result<(), Error> {
        let name = names::base(path);
        let is_copy = name.strip_suffix(DATASET_COPY).is_some_and(|hash| {
            hash.len() == 16 && hash.bytes().all(|c| matches!(c, b'0'..=b'9' | b'a'..=b'f'))
        });
        if !is_copy {
            return Err(Error::refused("remove", path, "it is no copy of a dataset"));
        }
        remove_one(path)
    }

    /// Removes the list of tiles that earlier versions wrote into a `.trickplay`
    /// directory.
    pub fn remove_trickplay_map(&self, path: &Path) -> Result<(), Error> {
        let in_tiles = path
            .ancestors()
            .nth(2)
            .is_some_and(|tiles| names::extension(&names::base(tiles)) == TRICKPLAY);
        if names::base(path) != TRICKPLAY_MAP || !in_tiles {
            let why = format!("it is no {TRICKPLAY_MAP} in a {TRICKPLAY} directory");
            return Err(Error::refused("remove", path, why));
        }
        remove_one(path)
    }

    /// Removes the `.liken` directory at the root of a library, which earlier
    /// versions wrote, and says whether there was something to remove. The model
    /// in its `titles` directory stays.
    pub fn remove_root_liken(&self, root: &Path) -> Result<bool, Error> {
        let liken = root.join(LIKEN);
        let found = match fs::symlink_metadata(&liken) {
            Err(error) if error.kind() == ErrorKind::NotFound => return Ok(false),
            found => found.at(&liken)?,
        };
        if !found.is_dir() {
            return remove_one(&liken).map(|()| true);
        }
        let (mut removed, mut kept) = (false, false);
        for entry in fs::read_dir(&liken).at(&liken)? {
            let entry = entry.at(&liken)?;
            let path = entry.path();
            if entry.file_name() == TITLES && entry.file_type().at(&path)?.is_dir() {
                kept = true;
            } else {
                remove_all(&path)?;
                removed = true;
            }
        }
        if !kept {
            return remove_one(&liken).map(|()| true);
        }
        Ok(removed)
    }

    /// Moves the biography or the headshot of a person to another entry, where a
    /// merge makes one person of two entries. A file that is there stays. It says
    /// whether it moved the file.
    pub fn move_contributor_file(&self, from: &Path, to: &Path) -> Result<bool, Error> {
        let name = names::base(from);
        let is_file = CONTRIBUTOR_FILES.contains(&name.as_str()) && names::base(to) == name;
        if !is_file || !in_contributor_entry(from) || !in_contributor_entry(to) {
            let why = format!("only a biography or a headshot of a {CONTRIBUTORS} entry can move");
            return Err(Error::refused("move", from, why));
        }
        match fs::hard_link(from, to) {
            Err(error) if error.kind() == ErrorKind::AlreadyExists => Ok(false),
            linked => {
                linked.at(to)?;
                remove_one(from).map(|()| true)
            }
        }
    }

    /// Removes the directory of a person whose `contributor.yaml` says only which
    /// entry took its place.
    pub fn remove_merged_entry(&self, directory: &Path) -> Result<(), Error> {
        let file = directory.join(CONTRIBUTOR);
        let held = read_contributor(&file)?;
        if !in_contributor_entry(&file) || !held.is_some_and(|(held, _)| held.is_merged()) {
            let why = format!("it is no {CONTRIBUTORS} entry with only the place of another one");
            return Err(Error::refused("remove", directory, why));
        }
        remove_all(directory)
    }
}

// Whether a file is in `.contributors/<two characters>/<person>/`.
fn in_contributor_entry(file: &Path) -> bool {
    file.ancestors()
        .nth(3)
        .is_some_and(|store| names::base(store) == CONTRIBUTORS)
}

/// Removes a file or an empty directory.
pub(crate) fn remove_one(path: &Path) -> Result<(), Error> {
    let found = fs::symlink_metadata(path).at(path)?;
    if found.is_dir() {
        fs::remove_dir(path).at(path)
    } else {
        fs::remove_file(path).at(path)
    }
}

/// Removes a file, or a directory with all that is in it. It is no error when
/// there is none.
pub(crate) fn remove_all(path: &Path) -> Result<(), Error> {
    let removed = match fs::symlink_metadata(path) {
        Ok(found) if found.is_dir() => fs::remove_dir_all(path),
        Ok(_) => fs::remove_file(path),
        Err(error) => Err(error),
    };
    match removed {
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(()),
        removed => removed.at(path),
    }
}

/// The name that a directory gets while it is removed.
pub(crate) fn orphan_aside(volume: &Volume, path: &Path) -> std::path::PathBuf {
    let aside = volume.temporary(&names::beside(path, "", ".orphan"));
    debug_assert!(names::base(&aside).contains(TEMPORARY_MARK));
    aside
}
