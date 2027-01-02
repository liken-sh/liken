//! Reads of a folder and a file on the volume.

use std::fs::{FileType, Metadata};
use std::io::{self, ErrorKind};
use std::path::{Component, Path, PathBuf};
use std::time::UNIX_EPOCH;

/// What is in a folder, in the order of the names.
#[derive(Debug, Default)]
pub struct Listing {
    pub entries: Vec<Entry>,
    /// How many names are no UTF-8. The catalog can't hold them, so the walk leaves them out.
    pub not_text: usize,
}

#[derive(Debug)]
pub struct Entry {
    pub name: String,
    kind: FileType,
}

impl Entry {
    /// Whether it is a folder. A link to a folder is none.
    pub fn is_folder(&self) -> bool {
        self.kind.is_dir()
    }
}

pub fn list(folder: &Path) -> io::Result<Listing> {
    let mut listing = Listing::default();
    for entry in std::fs::read_dir(folder)? {
        let entry = entry?;
        let Ok(name) = entry.file_name().into_string() else {
            listing.not_text += 1;
            continue;
        };
        match entry.file_type() {
            Ok(kind) => listing.entries.push(Entry { name, kind }),
            // It left the folder since the folder was listed.
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => return Err(error),
        }
    }
    listing
        .entries
        .sort_by(|one, other| one.name.cmp(&other.name));
    Ok(listing)
}

/// None for a file that is not there. Every other failure is an error, because a file that the walk
/// can't read is not a file that left.
pub fn read(path: &Path) -> io::Result<Option<Vec<u8>>> {
    or_gone(std::fs::read(path))
}

pub fn stat(path: &Path) -> io::Result<Option<Metadata>> {
    or_gone(std::fs::metadata(path))
}

fn or_gone<T>(read: io::Result<T>) -> io::Result<Option<T>> {
    match read {
        Ok(read) => Ok(Some(read)),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error),
    }
}

pub fn is_file(path: &Path) -> io::Result<bool> {
    Ok(stat(path)?.is_some_and(|held| !held.is_dir()))
}

/// When the file was last written, in Unix seconds.
pub fn modified(held: &Metadata) -> i64 {
    held.modified()
        .map(crate::catalog::days::seconds)
        .unwrap_or_else(|_| crate::catalog::days::seconds(UNIX_EPOCH))
}

/// The path of a file below the root, as the catalog has it. An entry of a ledger can name its
/// file with `.` or `..`.
pub fn relative(root: &Path, path: &Path) -> String {
    let Ok(below) = path.strip_prefix(root) else {
        return path.to_string_lossy().into_owned();
    };
    let mut plain = PathBuf::new();
    for part in below.components() {
        match part {
            Component::ParentDir if plain.file_name().is_some_and(|last| last != "..") => {
                plain.pop();
            }
            part => plain.push(part),
        }
    }
    if plain.as_os_str().is_empty() {
        ".".to_owned()
    } else {
        plain.to_string_lossy().into_owned()
    }
}

/// The last part of a path, which is a name from a [`Listing`].
pub fn name_of(path: &Path) -> String {
    path.file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .into_owned()
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::ffi::OsStr;
    use std::os::unix::ffi::OsStrExt;

    #[test]
    fn a_listing_has_the_names_that_are_text_in_their_order() {
        let folder = tempfile::tempdir().unwrap();
        let at = |name: &str| folder.path().join(name);
        std::fs::create_dir(at("b")).unwrap();
        std::fs::write(at("a.nfo"), "one").unwrap();
        std::os::unix::fs::symlink(at("b"), at("c")).unwrap();
        std::fs::write(folder.path().join(OsStr::from_bytes(b"\xff.mkv")), "").unwrap();

        let listing = list(folder.path()).unwrap();
        let held: Vec<(&str, bool)> = listing
            .entries
            .iter()
            .map(|entry| (entry.name.as_str(), entry.is_folder()))
            .collect();
        assert_eq!(
            (held, listing.not_text),
            (vec![("a.nfo", false), ("b", true), ("c", false)], 1)
        );
        assert_eq!(list(&at("none")).unwrap_err().kind(), ErrorKind::NotFound);
        assert_eq!(read(&at("none")).unwrap(), None);
        assert!(read(&at("b")).is_err());
        assert!(
            is_file(&at("a.nfo")).unwrap()
                && !is_file(&at("b")).unwrap()
                && !is_file(&at("none")).unwrap()
        );
    }

    #[test]
    fn a_path_is_told_by_its_place_below_the_root() {
        let root = Path::new("/library/films");
        for (path, told) in [
            ("/library/films/a/b.mkv", "a/b.mkv"),
            ("/library/films/a/./b.mkv", "a/b.mkv"),
            ("/library/films/a/../b.mkv", "b.mkv"),
            ("/library/films/../b.mkv", "../b.mkv"),
            ("/library/films", "."),
            ("/elsewhere/b.mkv", "/elsewhere/b.mkv"),
        ] {
            assert_eq!(relative(root, Path::new(path)), told);
        }
    }
}
