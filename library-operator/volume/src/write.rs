//! Writes files and directories to a volume.

mod lock;
mod owner;
mod remove;
mod replace;
mod tree;
mod update;

use std::fs::{self, File, OpenOptions};
use std::io::{self, ErrorKind, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::sync::Arc;

pub use lock::NfoLock;
pub(crate) use remove::{orphan_aside, remove_all, remove_one};

use crate::error::{At, Error};
use crate::names::{self, CONTRIBUTORS, LIKEN, TEMPORARY_MARK};
use owner::adopt_owner;
use update::read_if_there;

const FILE_MODE: u32 = 0o644;
const DIRECTORY_MODE: u32 = 0o755;

/// One writer to a volume. Its clones are the same writer.
#[derive(Clone, Debug)]
pub struct Volume {
    writer: Arc<str>,
    locks: Option<Arc<Path>>,
}

impl Volume {
    /// The name of each temporary file has the name of the Job, for a person who
    /// finds one, and a random number. Two pods can have the same name, in two
    /// clusters that share a volume, and with the number they never write to the
    /// same temporary file.
    pub fn new(job: &str) -> Self {
        let job = if job.is_empty() { "job" } else { job };
        Self {
            writer: format!("{job}-{}", names::random()).into(),
            locks: None,
        }
    }

    /// The directory for the locks of [`Volume::lock_nfo`]. It has to be local to
    /// the node, because a lock on a network volume does not reach the other
    /// containers.
    #[must_use]
    pub fn with_locks(self, directory: &Path) -> Self {
        Self {
            locks: Some(directory.into()),
            ..self
        }
    }

    /// The path of the temporary file for a target. It is in the same directory,
    /// so a rename lands it. Its name starts with a dot, because Jellyfin takes
    /// any other new name beside a video for new media, and reads the folder
    /// again.
    pub fn temporary(&self, target: &Path) -> PathBuf {
        names::beside(target, ".", &format!("{TEMPORARY_MARK}{}", self.writer))
    }

    /// The same for a file of this name in a directory.
    pub fn hidden_temporary(&self, directory: &Path, name: &str) -> PathBuf {
        self.temporary(&directory.join(name))
    }

    /// Writes a file, in place of the one that is there. It writes a temporary
    /// file, waits until the disk has it, and renames it, so nobody ever reads
    /// half of it.
    ///
    /// A file that has these bytes already stays as it is. Jellyfin takes each
    /// rename for a change of the title, and reads the title again. A symbolic
    /// link to these bytes is replaced, because a walk does not read through one.
    pub fn write(&self, target: &Path, bytes: &[u8]) -> Result<(), Error> {
        let held = read_if_there(target);
        if held.is_ok_and(|held| held.as_deref() == Some(bytes)) && is_regular(target) {
            return Ok(());
        }
        let temporary = self.temporary(target);
        self.stage(&temporary, bytes)?;
        fs::rename(&temporary, target)
            .at(target)
            .inspect_err(|_| self.clear(&temporary))
    }

    /// Writes a file only where there is none, and says whether it did. The file
    /// system decides, so a file that another tool writes at the same time stays.
    pub fn create_once(&self, target: &Path, bytes: &[u8]) -> Result<bool, Error> {
        let temporary = self.temporary(target);
        self.stage(&temporary, bytes)?;
        let linked = fs::hard_link(&temporary, target);
        self.clear(&temporary);
        landed(linked).at(target)
    }

    /// [`Volume::create_once`] for a temporary file that is already on the
    /// volume. The caller removes the temporary file afterwards, in any case.
    pub fn create_once_from(&self, temporary: &Path, target: &Path) -> Result<bool, Error> {
        check_mark("land", temporary)?;
        let directory = directory_of(target);
        self.make_directory(directory)?;
        adopt_owner(temporary, directory);
        sync(temporary)?;
        match landed(fs::hard_link(temporary, target)) {
            Ok(landed) => Ok(landed),
            // Some network volumes have no links.
            Err(_) => copy_once(temporary, target),
        }
    }

    /// Renames a temporary file onto its target, for a file that is too large to
    /// hold in memory.
    pub fn land(&self, temporary: &Path, target: &Path) -> Result<(), Error> {
        check_mark("move", temporary)?;
        if temporary.parent() != target.parent() {
            return Err(Error::refused(
                "move",
                temporary,
                "it is in another directory",
            ));
        }
        fs::rename(temporary, target).at(target)
    }

    /// Lands the partial file that a tool wrote, whose path is
    /// [`names::partial`] of the target.
    pub fn land_partial(&self, partial: &Path, target: &Path) -> Result<(), Error> {
        if !names::is_partial_of(target, partial) {
            let why = "it is not a partial file of its target";
            return Err(Error::refused("move", partial, why));
        }
        adopt_owner(partial, directory_of(target));
        sync(partial)?;
        fs::rename(partial, target).at(target)
    }

    /// [`Volume::write`] into a directory that may not be there yet.
    pub fn write_into(&self, directory: &Path, name: &str, bytes: &[u8]) -> Result<(), Error> {
        self.make_directory(directory)?;
        self.write(&directory.join(name), bytes)
    }

    /// [`Volume::create_once`] into a directory that may not be there yet.
    pub fn create_into(&self, directory: &Path, name: &str, bytes: &[u8]) -> Result<bool, Error> {
        self.make_directory(directory)?;
        self.create_once(&directory.join(name), bytes)
    }

    /// Makes a directory, and those above it inside `.liken` or `.contributors`.
    /// The folder around it has to be there. A title can leave the volume during
    /// the work on it, and its folder must not come back without the film.
    pub fn make_directory(&self, directory: &Path) -> Result<(), Error> {
        let holder = holding_folder(directory);
        fs::symlink_metadata(holder).at(holder)?;
        let mut made = Vec::new();
        let mut held = directory;
        loop {
            match fs::symlink_metadata(held) {
                Ok(_) => break,
                Err(error) if error.kind() == ErrorKind::NotFound => made.push(held),
                Err(error) => return Err(Error::io(held, error)),
            }
            held = directory_of(held);
        }
        let mut builder = fs::DirBuilder::new();
        let builder = builder.recursive(true).mode(DIRECTORY_MODE);
        builder.create(directory).at(directory)?;
        for path in made {
            adopt_owner(path, held);
        }
        Ok(())
    }

    // Writes a temporary file, and waits until the disk has it. Anybody can guess
    // its name, so this does not write through a link that is there.
    pub(crate) fn stage(&self, temporary: &Path, bytes: &[u8]) -> Result<(), Error> {
        let mut file = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .mode(FILE_MODE)
            .custom_flags(libc::O_NOFOLLOW)
            .open(temporary)
            .at(temporary)?;
        file.write_all(bytes)
            .and_then(|()| file.sync_all())
            .at(temporary)
            .inspect_err(|_| self.clear(temporary))?;
        adopt_owner(temporary, directory_of(temporary));
        Ok(())
    }

    // Removes a temporary file after another step failed, whose error counts. A
    // file that stays is removed by a later walk.
    fn clear(&self, temporary: &Path) {
        let _ = self.remove_temporary(temporary);
    }
}

fn directory_of(path: &Path) -> &Path {
    path.parent()
        .filter(|parent| !parent.as_os_str().is_empty())
        .unwrap_or(Path::new(if path.is_absolute() { "/" } else { "." }))
}

// The folder that has to be there before a directory is made. Everything from
// the first `.liken` or `.contributors` on belongs to this project.
fn holding_folder(directory: &Path) -> &Path {
    let own = directory.ancestors().skip(1).filter(|path| {
        path.file_name()
            .is_some_and(|name| name == LIKEN || name == CONTRIBUTORS)
    });
    directory_of(own.last().unwrap_or(directory))
}

fn is_regular(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|found| found.is_file())
}

fn check_mark(doing: &str, temporary: &Path) -> Result<(), Error> {
    if names::base(temporary).contains(TEMPORARY_MARK) {
        return Ok(());
    }
    let why = format!("its name does not have {TEMPORARY_MARK}");
    Err(Error::refused(doing, temporary, why))
}

fn landed(linked: io::Result<()>) -> io::Result<bool> {
    match linked {
        Ok(()) => Ok(true),
        Err(error) if error.kind() == ErrorKind::AlreadyExists => Ok(false),
        Err(error) => Err(error),
    }
}

// Waits until the disk has a file, or the entries of a directory.
fn sync(path: &Path) -> Result<(), Error> {
    File::open(path).and_then(|file| file.sync_all()).at(path)
}

fn copy_once(temporary: &Path, target: &Path) -> Result<bool, Error> {
    let created = OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(FILE_MODE)
        .open(target);
    let mut file = match created {
        Ok(file) => file,
        Err(error) if error.kind() == ErrorKind::AlreadyExists => return Ok(false),
        Err(error) => return Err(Error::io(target, error)),
    };
    let mut from = File::open(temporary).at(temporary)?;
    io::copy(&mut from, &mut file)
        .and_then(|_| file.sync_all())
        .at(target)?;
    adopt_owner(target, directory_of(target));
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;

    // A volume without links can't be had in a test, so this takes the way that
    // is for one.
    #[test]
    fn a_copy_never_replaces_a_file() {
        let dir = tempfile::tempdir().unwrap();
        let (from, to) = (dir.path().join("from"), dir.path().join("to"));
        fs::write(&from, "new").unwrap();

        assert!(copy_once(&from, &to).unwrap());
        fs::write(&from, "newer").unwrap();
        assert!(!copy_once(&from, &to).unwrap());

        assert_eq!(fs::read_to_string(&to).unwrap(), "new");
    }

    #[test]
    fn the_folder_around_a_directory() {
        let cases = [
            ("/films/A/.liken", "/films/A"),
            ("/films/A/.liken/titles", "/films/A"),
            ("/films/.contributors/jo/jo-doe/.liken", "/films"),
            ("/films/A/A.trickplay", "/films/A"),
            ("A/.liken", "A"),
            (".liken", "."),
        ];
        for (directory, holder) in cases {
            assert_eq!(
                holding_folder(Path::new(directory)),
                Path::new(holder),
                "{directory}"
            );
        }
    }
}
