//! The lock that gives one process at a time a session's outbox
//! directory.
//!
//! Kubernetes can run two pods of one session together. A pod that was
//! deleted by force can still write while its replacement starts, and
//! the archive `Job` can start before the recorder pod has ended.

use std::fs::{File, OpenOptions};
use std::io;
use std::os::unix::fs::MetadataExt;
use std::path::Path;
use std::time::Duration;

use rustix::fs::{FlockOperation, flock};
use rustix::io::Errno;

/// The name of the lock file in the session's outbox directory.
///
/// The lock is on a file and not on the directory, because Linux's NFS
/// client implements an exclusive flock as a byte-range lock, which
/// needs a file open for writing.
pub const FILE_NAME: &str = "lock";

/// An exclusive lock. The kernel releases it when the process ends,
/// however it ends.
#[derive(Debug)]
pub struct Lock {
    _file: File,
}

/// How often to look whether another process has released the lock, and
/// how many times. `flock` can wait, but not with a limit.
const PAUSE: Duration = Duration::from_secs(1);
pub const ATTEMPTS: u32 = 30;

/// Waits between two attempts to take a lock.
pub fn pause() {
    std::thread::sleep(PAUSE);
}

/// Says that [`Lock::acquire`] gave up.
pub fn held_message(directory: &Path) -> String {
    format!(
        "another process still has {} after {ATTEMPTS} attempts",
        directory.display()
    )
}

impl Lock {
    /// Takes the lock, and waits for a process that is about to end. A
    /// recorder that got SIGTERM needs seconds to finish. Returns `None`
    /// when the other process still has it after [`ATTEMPTS`].
    pub fn acquire(directory: &Path, pause: &mut dyn FnMut()) -> io::Result<Option<Self>> {
        for attempt in 1..=ATTEMPTS {
            if let Some(lock) = Self::try_acquire(directory)? {
                return Ok(Some(lock));
            }
            if attempt < ATTEMPTS {
                pause();
            }
        }
        Ok(None)
    }

    /// Takes the lock, or returns `None` when another process has it.
    ///
    /// Every command comes through here before it touches a session's
    /// files. So this is also where a symbolic link is refused: behind one,
    /// the files belong to another session, and `discard` would delete them.
    pub fn try_acquire(directory: &Path) -> io::Result<Option<Self>> {
        if !directory.symlink_metadata()?.is_dir() {
            return Err(Errno::NOTDIR.into());
        }
        let path = directory.join(FILE_NAME);
        let file = OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .open(&path)?;
        match flock(&file, FlockOperation::NonBlockingLockExclusive) {
            Ok(()) => {}
            Err(Errno::AGAIN) => return Ok(None),
            Err(error) => return Err(error.into()),
        }
        // The archive deletes the lock file with the directory. A process
        // that opened the file before that locks a file that no longer
        // has a name, and another process can lock its replacement.
        match path.metadata() {
            Ok(named) if named.ino() == file.metadata()?.ino() => Ok(Some(Self { _file: file })),
            Ok(_) => Ok(None),
            Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(None),
            Err(error) => Err(error),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn a_second_process_is_refused_until_the_first_one_ends() {
        let directory = tempfile::tempdir().unwrap();
        let first = Lock::try_acquire(directory.path()).unwrap();
        assert!(first.is_some());
        assert!(Lock::try_acquire(directory.path()).unwrap().is_none());
        drop(first);
        assert!(Lock::try_acquire(directory.path()).unwrap().is_some());
    }

    #[test]
    fn a_lock_whose_file_was_deleted_does_not_stop_the_next_process() {
        let directory = tempfile::tempdir().unwrap();
        let _first = Lock::try_acquire(directory.path()).unwrap().unwrap();
        fs::remove_file(directory.path().join(FILE_NAME)).unwrap();
        assert!(Lock::try_acquire(directory.path()).unwrap().is_some());
    }

    #[test]
    fn a_missing_directory_is_an_error() {
        let directory = tempfile::tempdir().unwrap();
        let error = Lock::try_acquire(&directory.path().join("absent")).unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::NotFound);
    }

    #[test]
    fn a_link_to_the_directory_of_another_session_is_refused() {
        let outbox = tempfile::tempdir().unwrap();
        fs::create_dir(outbox.path().join("other")).unwrap();
        std::os::unix::fs::symlink("other", outbox.path().join("session")).unwrap();
        let error = Lock::try_acquire(&outbox.path().join("session")).unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::NotADirectory);
        assert_eq!(
            fs::read_dir(outbox.path().join("other")).unwrap().count(),
            0
        );
    }
}
