//! The files with which the operator asks for a restart of weston.
//!
//! Before the operator signals weston, it writes a file that is named for weston's process id
//! into a volume that both containers mount. The containers share one process namespace, so
//! both read the same id. The file applies only to that process, and not to the weston
//! that replaces it.

use std::io::{self, ErrorKind};
use std::path::{Path, PathBuf};

pub struct Requests(PathBuf);

impl Requests {
    pub fn at(directory: &Path) -> Requests {
        Requests(directory.to_owned())
    }

    /// Reports whether the operator asked for the restart of this process, and removes the file.
    pub fn take(&self, pid: u32) -> bool {
        std::fs::remove_file(self.0.join(pid.to_string())).is_ok()
    }

    /// Removes the files of the last container, because another process can have one of those
    /// ids now.
    pub fn clear(&self) -> io::Result<()> {
        match std::fs::remove_dir_all(&self.0) {
            Err(error) if error.kind() != ErrorKind::NotFound => Err(error),
            _ => Ok(()),
        }
    }
}
