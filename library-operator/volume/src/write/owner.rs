//! Who owns what this crate makes: the owner of the folder around it. Radarr and
//! Sonarr own their folders, and change and remove the files in them. Radarr
//! fails an import when it can't write the `movie.nfo` in its folder.

use std::fs;
use std::os::unix::fs::{MetadataExt, lchown};
use std::path::Path;

/// Gives a path the owner and the group of a directory. A failure is no error: a
/// program that is not root can't do it, and some network volumes refuse it. The
/// file then has the owner of the program.
pub(super) fn adopt_owner(path: &Path, directory: &Path) {
    if let Ok(found) = fs::metadata(directory) {
        let _ = lchown(path, Some(found.uid()), Some(found.gid()));
    }
}

/// The same for a directory and everything in it.
pub(super) fn adopt_tree_owner(root: &Path, directory: &Path) {
    adopt_owner(root, directory);
    let is_directory = fs::symlink_metadata(root).is_ok_and(|found| found.is_dir());
    let entries = is_directory.then(|| fs::read_dir(root).ok()).flatten();
    for entry in entries.into_iter().flatten().flatten() {
        adopt_tree_owner(&entry.path(), directory);
    }
}
