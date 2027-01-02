//! A watch for a file that arrives in a directory.

use std::ffi::{CString, OsStr};
use std::io::{self, ErrorKind};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

use rustix::fs::inotify::{CreateFlags, ReadFlags, Reader, WatchFlags, add_watch, init};

/// An inotify watch on a directory for one name. A file that is created with the name or renamed
/// to it arrives, and so does a socket that a server binds there.
pub struct Arrivals {
    watch: OwnedFd,
    name: CString,
}

impl Arrivals {
    /// Watches for the file at `path`. Open the watch before the first look at the file, so that
    /// no arrival falls between the two.
    pub fn of(path: &Path) -> io::Result<Arrivals> {
        let name = path.file_name().unwrap_or(OsStr::new("")).as_bytes();
        let watch = init(CreateFlags::CLOEXEC | CreateFlags::NONBLOCK)?;
        let directory = path.parent().unwrap_or(Path::new("."));
        add_watch(&watch, directory, WatchFlags::CREATE | WatchFlags::MOVED_TO)?;
        Ok(Arrivals {
            watch,
            name: CString::new(name).map_err(|_| ErrorKind::InvalidInput)?,
        })
    }

    /// Reports whether the file arrived since the last call. After the kernel dropped events, or
    /// ended the watch because the directory is gone, it says yes, so that the caller looks.
    pub fn arrived(&self) -> bool {
        let mut buffer = [MaybeUninit::uninit(); 4096];
        let mut events = Reader::new(&self.watch, &mut buffer);
        let mut arrived = false;
        while let Ok(event) = events.next() {
            arrived |= event
                .events()
                .intersects(ReadFlags::QUEUE_OVERFLOW | ReadFlags::IGNORED)
                || event.file_name() == Some(self.name.as_c_str());
        }
        arrived
    }
}

impl AsFd for Arrivals {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.watch.as_fd()
    }
}
