//! `recorder discard`: deletes a session's audio from the outbox, for a
//! person who doesn't want to keep it.
//!
//! It never opens the archive. Its report has the form of the archive's
//! report, so the operator reads both in the same way.

use std::fs;
use std::io;
use std::path::Path;

use crate::lock::{self, Lock};
use crate::report::{Failure, Reason, Report};
use crate::session::Session;
use crate::volume::sync_directory;

/// Deletes the session's directory. It's a success when there is none.
pub fn run(session: &Session, outbox: &Path) -> Report {
    discard(session, outbox, &mut lock::pause)
}

fn discard(session: &Session, outbox: &Path, pause: &mut dyn FnMut()) -> Report {
    let directory = outbox.join(&session.uid);
    let failure = match Lock::acquire(&directory, pause) {
        Ok(Some(_lock)) => delete(&directory, outbox).err().map(|error| {
            let message = format!("deleting {}: {error}", directory.display());
            (Reason::OutboxFailed, message)
        }),
        Ok(None) => Some((Reason::OutboxLocked, lock::held_message(&directory))),
        Err(error) if error.kind() == io::ErrorKind::NotFound => None,
        Err(error) => {
            let message = format!("locking {}: {error}", directory.display());
            Some((Reason::OutboxFailed, message))
        }
    };
    Report {
        directory: session.directory.clone(),
        failed: failure
            .into_iter()
            .map(|(reason, message)| Failure {
                file: None,
                reason,
                message,
            })
            .collect(),
        ..Report::default()
    }
}

/// Deletes the lock file last, so no other process can take the lock of a
/// directory that still has files.
fn delete(directory: &Path, outbox: &Path) -> io::Result<()> {
    for entry in fs::read_dir(directory)? {
        let entry = entry?;
        if entry.file_name() == lock::FILE_NAME {
            continue;
        }
        if entry.file_type()?.is_dir() {
            fs::remove_dir_all(entry.path())?;
        } else {
            fs::remove_file(entry.path())?;
        }
    }
    fs::remove_file(directory.join(lock::FILE_NAME))?;
    fs::remove_dir(directory)?;
    sync_directory(outbox)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::session::tests::EXAMPLE;
    use tempfile::TempDir;

    /// An outbox with the files of two sessions.
    fn outbox() -> (TempDir, Session) {
        let outbox = tempfile::tempdir().unwrap();
        let session = Session::parse(EXAMPLE).unwrap();
        for name in [session.uid.as_str(), "another-session"] {
            let directory = outbox.path().join(name);
            fs::create_dir(&directory).unwrap();
            for file in ["kick.wav", "gaps.jsonl", "lock", "an-unknown-file"] {
                fs::write(directory.join(file), "x").unwrap();
            }
        }
        (outbox, session)
    }

    #[test]
    fn only_the_directory_of_the_session_goes_and_a_second_run_succeeds() {
        let (outbox, session) = outbox();
        for _ in 0..2 {
            let report = discard(&session, outbox.path(), &mut || ());
            assert_eq!((report.exit_status(), report.archived.len()), (0, 0));
            assert!(!report.complete);
            assert!(!outbox.path().join(&session.uid).exists());
        }
        let others = fs::read_dir(outbox.path().join("another-session")).unwrap();
        assert_eq!(others.count(), 4);
    }

    #[test]
    fn a_session_that_another_process_has_is_kept() {
        let (outbox, session) = outbox();
        let directory = outbox.path().join(&session.uid);
        let _held = Lock::try_acquire(&directory).unwrap();
        let report = discard(&session, outbox.path(), &mut || ());
        assert_eq!(report.failed[0].reason, Reason::OutboxLocked);
        assert_eq!(report.exit_status(), 1);
        assert!(directory.join("kick.wav").exists());
    }

    #[test]
    fn a_recorder_that_is_finishing_gets_the_time_to_do_so() {
        let (outbox, session) = outbox();
        let mut held = Lock::try_acquire(&outbox.path().join(&session.uid)).unwrap();
        let report = discard(&session, outbox.path(), &mut || held = None);
        assert_eq!(report.failed, []);
    }

    #[test]
    fn a_link_to_the_directory_of_another_session_deletes_nothing() {
        let (outbox, session) = outbox();
        let directory = outbox.path().join(&session.uid);
        fs::remove_dir_all(&directory).unwrap();
        std::os::unix::fs::symlink("another-session", &directory).unwrap();
        let report = discard(&session, outbox.path(), &mut || ());
        assert_eq!(report.failed[0].reason, Reason::OutboxFailed);
        let others = fs::read_dir(outbox.path().join("another-session")).unwrap();
        assert_eq!(others.count(), 4);
    }
}
