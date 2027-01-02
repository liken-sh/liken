//! Deletes a centering frame after its solve. Every other file of an outbox is
//! a picture that somebody waited for, and the only copy of it, so this
//! deletes nothing else.

use std::ffi::OsString;
use std::io;
use std::os::fd::OwnedFd;
use std::path::Path;

use rustix::fs::{AtFlags, CWD, Mode, OFlags, ResolveFlags};
use rustix::io::Errno;

use crate::layout::{CENTERING, EXTENSION};
use crate::listing::entries;

/// Returns why a text can't be a FRAMEID, which is the name of one file with no
/// path and no pattern in it.
pub fn refusal(frame_id: &str) -> Option<String> {
    let path = matches!(frame_id, "" | "." | "..") || frame_id.contains(['/', '\0']);
    let pattern = frame_id.contains(['\\', '*', '?', '[']);
    (path || pattern).then(|| format!("{frame_id:?} is not a FRAMEID"))
}

/// Deletes the centering frame with a FRAMEID, of every camera and every
/// reservation. Returns false when there is none.
pub fn delete(outbox: &Path, frame_id: &str) -> io::Result<bool> {
    let name = format!("{frame_id}{EXTENSION}");
    let mut deleted = false;
    for camera in directories(outbox) {
        for reservation in directories(&outbox.join(&camera)) {
            let directory = Path::new(&camera).join(reservation).join(CENTERING);
            let Ok(centering) = open(outbox, &directory) else {
                continue;
            };
            match rustix::fs::unlinkat(&centering, &name, AtFlags::empty()) {
                Ok(()) => deleted = true,
                Err(Errno::NOENT) => {}
                Err(error) => {
                    let error = io::Error::from(error);
                    let path = outbox.join(directory).join(name);
                    let why = format!("deleting {}: {error}", path.display());
                    return Err(io::Error::new(error.kind(), why));
                }
            }
        }
    }
    Ok(deleted)
}

/// Opens a directory of the outbox. The kernel refuses a path with a link
/// anywhere in it, so the directory is the one that the path says. A check
/// before the open could pass, and a link could take the place of the
/// directory before the delete.
fn open(outbox: &Path, directory: &Path) -> rustix::io::Result<OwnedFd> {
    let flags = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::CLOEXEC;
    let root = rustix::fs::openat(CWD, outbox, flags, Mode::empty())?;
    let resolve = ResolveFlags::BENEATH | ResolveFlags::NO_SYMLINKS;
    rustix::fs::openat2(&root, directory, flags, Mode::empty(), resolve)
}

/// The names of the directories in a directory. One that can't be read has no
/// frame that this could delete.
fn directories(directory: &Path) -> impl Iterator<Item = OsString> {
    let entries = entries(directory).unwrap_or_default().into_iter();
    entries.filter_map(|(name, kind)| kind.is_dir().then_some(name))
}
