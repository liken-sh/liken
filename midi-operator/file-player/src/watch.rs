use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::path::Path;

use clock::error_text;
use rustix::fs::inotify::{CreateFlags, WatchFlags, add_watch, init};

/// A write counts when its file is closed. ATTRIB is a chmod, which can let the program
/// read a file. The kubelet replaces the files of a ConfigMap by renaming a link in their
/// directory.
const CHANGES: WatchFlags = WatchFlags::CLOSE_WRITE
    .union(WatchFlags::CREATE)
    .union(WatchFlags::MOVED_TO)
    .union(WatchFlags::MOVED_FROM)
    .union(WatchFlags::ATTRIB)
    .union(WatchFlags::DELETE)
    .union(WatchFlags::DELETE_SELF)
    .union(WatchFlags::MOVE_SELF);

/// Says when the files in some directories change. The kernel reports it (inotify), so
/// nothing reads them on a timer.
pub struct Watch(OwnedFd);

impl Watch {
    /// Starts a watch of no directory.
    pub fn start() -> Result<Self, String> {
        init(CreateFlags::CLOEXEC | CreateFlags::NONBLOCK)
            .map(Self)
            .map_err(|error| format!("opening an inotify instance: {}", error_text(&error.into())))
    }

    /// Watches a directory, and not the ones in it. Adding one again does nothing. Add a
    /// directory before you read it, so that no change is lost between the two.
    pub fn add(&self, directory: &Path) -> Result<(), String> {
        add_watch(&self.0, directory, CHANGES | WatchFlags::ONLYDIR)
            .map(drop)
            .map_err(|error| {
                format!(
                    "watching {}: {}",
                    directory.display(),
                    error_text(&error.into())
                )
            })
    }

    /// Returns whether something changed since the last call. One answer can stand for many
    /// changes, and one that was lost in the kernel's queue counts too. So read everything
    /// again.
    pub fn changed(&self) -> bool {
        let mut events = [0; 4096];
        let mut changed = false;
        while rustix::io::read(&self.0, &mut events).is_ok_and(|length| length > 0) {
            changed = true;
        }
        changed
    }
}

impl AsFd for Watch {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.0.as_fd()
    }
}
