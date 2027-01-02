//! What is in an outbox: its free space, and the frames of the targets.

use std::ffi::OsString;
use std::fs::{self, DirEntry, FileType};
use std::io;
use std::path::Path;

use crate::layout;

/// The free space that statfs reports for the outbox, in bytes. For a claim of
/// local-path, that is the space of the node's file system, which all of those
/// claims share, and not the size that the claim asked for.
pub fn free(outbox: &Path) -> io::Result<i64> {
    let stat = rustix::fs::statfs(outbox)?;
    Ok(stat.f_bavail as i64 * stat.f_bsize as i64)
}

/// The paths of the frames in the targets' directories. Each directory is in
/// the order of its names. The list leaves out the centering frames, and every
/// file that isn't a frame. A link counts as a file, so nothing outside the
/// outbox is in the list.
pub fn frames(outbox: &Path) -> io::Result<Vec<String>> {
    let mut frames = Vec::new();
    walk(outbox, "", &mut frames)?;
    Ok(frames)
}

fn walk(directory: &Path, path: &str, frames: &mut Vec<String>) -> io::Result<()> {
    for (name, kind) in entries(directory)? {
        let below = format!("{path}{}", name.to_string_lossy());
        if kind.is_dir() {
            walk(&directory.join(name), &format!("{below}/"), frames)?;
        } else if let Ok(Some(_)) = layout::target(&below) {
            frames.push(below);
        }
    }
    Ok(())
}

/// The names in a directory, in order. The type is that of a link itself, and
/// not of what it points at.
pub fn entries(directory: &Path) -> io::Result<Vec<(OsString, FileType)>> {
    entries_by(directory, DirEntry::file_type)
}

/// Some file systems list a name without its type, and the type is then another
/// question. A file that goes away before that question isn't in the directory.
fn entries_by(
    directory: &Path,
    kind: impl Fn(&DirEntry) -> io::Result<FileType>,
) -> io::Result<Vec<(OsString, FileType)>> {
    let read = || {
        let mut entries = Vec::new();
        for entry in fs::read_dir(directory)? {
            let entry = entry?;
            match kind(&entry) {
                Ok(kind) => entries.push((entry.file_name(), kind)),
                Err(error) if error.kind() == io::ErrorKind::NotFound => {}
                Err(error) => return Err(error),
            }
        }
        entries.sort_by(|a, b| a.0.cmp(&b.0));
        Ok(entries)
    };
    read().map_err(|error: io::Error| {
        let why = format!("reading {}: {error}", directory.display());
        io::Error::new(error.kind(), why)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The type of an entry, on a file system that doesn't list it.
    fn asked(entry: &DirEntry) -> io::Result<FileType> {
        Ok(fs::symlink_metadata(entry.path())?.file_type())
    }

    #[test]
    fn a_file_that_goes_away_during_the_listing_is_left_out() {
        let outbox = tempfile::tempdir().unwrap();
        for name in ["M42_0001.fits", "M42_0002.fits", "M42_0003.fits"] {
            fs::write(outbox.path().join(name), "").unwrap();
        }
        let entries = entries_by(outbox.path(), |entry| {
            if entry.file_name() == "M42_0002.fits" {
                fs::remove_file(entry.path())?;
            }
            asked(entry)
        });
        let names: Vec<_> = entries.unwrap().into_iter().map(|(name, _)| name).collect();
        assert_eq!(names, ["M42_0001.fits", "M42_0003.fits"]);
    }

    #[test]
    fn a_type_that_cannot_be_read_fails_the_listing() {
        let outbox = tempfile::tempdir().unwrap();
        fs::write(outbox.path().join("M42_0001.fits"), "").unwrap();
        let refused = entries_by(outbox.path(), |_| {
            Err(io::ErrorKind::PermissionDenied.into())
        });
        assert_eq!(refused.unwrap_err().kind(), io::ErrorKind::PermissionDenied);
    }
}
