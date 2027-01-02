//! The lock of an `.nfo` file. Several containers of a pod change the `.nfo` file
//! of one title. Each reads it, changes its own elements, and writes it, so two
//! at once would lose a change.

use std::fs::{self, File, OpenOptions};
use std::io::ErrorKind;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};

use sha2::{Digest, Sha256};

use super::Volume;
use crate::contributor::hexadecimal;
use crate::error::{At, Error};

const DIRECTORY: &str = "nfo";

/// The lock is held until this is dropped.
#[derive(Debug)]
#[must_use = "the lock ends when this is dropped"]
pub struct NfoLock {
    _file: Option<File>,
}

impl Volume {
    /// Waits for the lock of an `.nfo` file. A volume without a directory for
    /// locks has one writer, and then there is nothing to wait for.
    pub fn lock_nfo(&self, path: &Path) -> Result<NfoLock, Error> {
        let Some(locks) = &self.locks else {
            return Ok(NfoLock { _file: None });
        };
        let directory = locks.join(DIRECTORY);
        fs::create_dir_all(&directory).at(&directory)?;
        let lock = directory.join(lock_name(path));
        let file = OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .mode(0o644)
            .open(&lock)
            .at(&lock)?;
        loop {
            match file.lock() {
                Err(error) if error.kind() == ErrorKind::Interrupted => {}
                locked => break locked.at(&lock)?,
            }
        }
        Ok(NfoLock { _file: Some(file) })
    }
}

// A path can be too long for a name, so the lock has a hash of it.
fn lock_name(path: &Path) -> String {
    let path: PathBuf = path.components().collect();
    let hash = Sha256::digest(path.as_os_str().as_bytes());
    format!("{}.lock", hexadecimal(&hash[..16]))
}
