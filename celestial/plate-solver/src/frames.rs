//! The directory of the frames, and the files in it that a question can
//! name.

use std::fs::File;
use std::io;
use std::os::fd::OwnedFd;
use std::path::Path;

use rustix::fs::{CWD, Mode, OFlags, ResolveFlags};

use crate::failure::{Failure, short};
use crate::fits::{Error, Image};

/// Opens the frame at a path relative to the directory.
pub fn open(directory: &Path, frame: &str) -> Result<Image, Failure> {
    let failed = |error: io::Error| {
        let directory = directory.display();
        Failure::Internal(format!(
            "opening the directory of the frames {directory}: {error}"
        ))
    };
    let flags = OFlags::RDONLY | OFlags::DIRECTORY | OFlags::CLOEXEC;
    let root = rustix::fs::openat(CWD, directory, flags, Mode::empty());
    let file = open_beneath(&root.map_err(|error| failed(error.into()))?, frame)?;
    let frame = short(frame);
    Image::open(file).map_err(|error| match error {
        Error::Bad(why) => Failure::Refused(format!("frame: {frame:?}: {why}")),
        Error::Unfinished(why) => Failure::Unfinished(format!("frame: {frame:?}: {why}")),
        Error::Read(error) => Failure::Internal(format!("reading {frame:?}: {error}")),
    })
}

/// Opens a file under a directory. The kernel refuses a path that leaves
/// the directory while it resolves the path, through `..`, through a link,
/// or because it is absolute. A check of the path before the open could
/// pass, and a link could change before the open.
fn open_beneath(root: &OwnedFd, frame: &str) -> Result<File, Failure> {
    // Opening a named pipe without NONBLOCK waits for a writer.
    let flags = OFlags::RDONLY | OFlags::CLOEXEC | OFlags::NONBLOCK;
    let resolve = ResolveFlags::BENEATH | ResolveFlags::NO_MAGICLINKS;
    let opened = rustix::fs::openat2(root, frame, flags, Mode::empty(), resolve);
    let frame = short(frame);
    let file = File::from(opened.map_err(|error| match error {
        rustix::io::Errno::NOENT => Failure::Refused(format!("frame: {frame:?} does not exist")),
        rustix::io::Errno::XDEV => Failure::Refused(format!(
            "frame: {frame:?} leaves the directory of the frames"
        )),
        error => Failure::Refused(format!(
            "frame: opening {frame:?}: {}",
            io::Error::from(error)
        )),
    })?);
    let kind = file.metadata().map(|metadata| metadata.is_file());
    match kind {
        Ok(true) => Ok(file),
        _ => Err(Failure::Refused(format!("frame: {frame:?} is not a file"))),
    }
}
