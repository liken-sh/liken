//! The changes of the phases volume.

use std::io;
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::path::Path;

use rustix::fs::inotify::{self, CreateFlags, WatchFlags};
use rustix::io::{Errno, read};

use crate::ending::{Ended, Ending};

/// An inotify watch on a directory. A mark arrives by a rename. A process that ends closes its
/// running file, which is a close after a write.
#[derive(Debug)]
pub struct Watch(OwnedFd);

impl Watch {
    pub fn of(directory: &Path) -> io::Result<Self> {
        let watch = inotify::init(CreateFlags::CLOEXEC | CreateFlags::NONBLOCK)?;
        inotify::add_watch(
            &watch,
            directory,
            WatchFlags::CREATE | WatchFlags::MOVED_TO | WatchFlags::CLOSE_WRITE,
        )?;
        Ok(Watch(watch))
    }

    /// Waits for a change after the last call.
    pub fn changed(&self, ending: &Ending) -> Result<(), Ended> {
        ending.wait_for(&[self.as_fd()], None)?;
        self.seen();
        Ok(())
    }

    /// Takes the changes that came so far, for a caller that waits for more than this watch with
    /// `Ending::wait_for`. What changed doesn't matter, because the caller reads every mark again.
    pub fn seen(&self) {
        let mut events = [const { MaybeUninit::<u8>::uninit() }; 4096];
        while !matches!(read(&self.0, &mut events), Err(error) if error != Errno::INTR) {}
    }
}

impl AsFd for Watch {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.0.as_fd()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::time::Duration;

    #[test]
    fn a_change_is_ready_until_it_is_seen() {
        let directory = tempfile::tempdir().unwrap();
        let (ending, _end) = Ending::by_hand().unwrap();
        let watch = Watch::of(directory.path()).unwrap();
        let ready = || {
            ending
                .wait_for(&[watch.as_fd()], Some(Duration::ZERO))
                .unwrap()
        };
        assert!(!ready());
        for name in ["one", "two"] {
            fs::write(directory.path().join(name), "").unwrap();
        }
        assert!(ready());
        watch.changed(&ending).unwrap();
        assert!(!ready());
    }
}
