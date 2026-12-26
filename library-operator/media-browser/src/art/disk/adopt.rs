// The cache of a release that kept it in the root of the volume, where this one
// has a directory for it. Without the move, the old files would hold the space
// that the budget counts as free. The move is one rename of the directory `v1`,
// so it copies nothing, and the pictures need no second decode.

use std::fs;
use std::path::Path;

use super::{VERSION, trim};

/// Make the directory of the cache, and move the cache beside it into it. This
/// happens once, when the directory is new. A directory that was there, or
/// one whose parent is missing too, takes nothing.
pub(super) fn adopt(root: &Path) -> Result<(), String> {
    let Some(parent) = root.parent() else {
        return Ok(());
    };
    // The cache is checked before the directory is made, because the next
    // start does not look again.
    if root.symlink_metadata().is_ok() {
        return Ok(());
    }
    let old = parent.join(VERSION);
    let checked = holds_pictures(&old);
    // The cache makes the directory itself after a failure here, or says why
    // it cannot.
    if fs::create_dir(root).is_err() || !checked? {
        return Ok(());
    }
    fs::rename(&old, root.join(VERSION)).map_err(|error| format!("{}: {error}", old.display()))
}

// Whether this directory is a cache with a picture in it. The parent of the
// cache can be any directory of a person's machine, and `v1` is a common name,
// so one file that the cache did not write leaves the whole directory where it
// is. The type of each entry is that of the entry itself, so a link is such a
// file and is not followed.
fn holds_pictures(old: &Path) -> Result<bool, String> {
    let at = |path: &Path, error: std::io::Error| format!("{}: {error}", path.display());
    let foreign = |path: &Path| Err(format!("{} is not of the cache", path.display()));
    match old.symlink_metadata() {
        Ok(metadata) if metadata.is_dir() => {}
        _ => return Ok(false),
    }
    let mut pictures = false;
    for shard in fs::read_dir(old).map_err(|error| at(old, error))? {
        let shard = shard.map_err(|error| at(old, error))?;
        let path = shard.path();
        let is_dir = shard
            .file_type()
            .map_err(|error| at(&path, error))?
            .is_dir();
        if !is_dir || !trim::valid_shard(&shard.file_name().to_string_lossy()) {
            return foreign(&path);
        }
        for file in fs::read_dir(&path).map_err(|error| at(&path, error))? {
            let file = file.map_err(|error| at(&path, error))?;
            let path = file.path();
            let is_file = file
                .file_type()
                .map_err(|error| at(&path, error))?
                .is_file();
            let name = file.file_name();
            let name = name.to_string_lossy();
            if !is_file || !(trim::valid_name(&name) || unfinished(&name)) {
                return foreign(&path);
            }
            pictures = true;
        }
    }
    Ok(pictures)
}

// The name of a file that a cache was still writing when it stopped, as
// `publish_with_flush` makes it. The scan of the new place deletes it.
fn unfinished(name: &str) -> bool {
    let number = |text: &str| !text.is_empty() && text.bytes().all(|byte| byte.is_ascii_digit());
    name.strip_prefix(".tmp-")
        .and_then(|rest| rest.split_once('-'))
        .is_some_and(|(process, count)| number(process) && number(count))
}
