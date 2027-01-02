//! Changes a file that another writer can change at the same time. Two clusters
//! can have one volume, and each runs its own Jobs on it. No lock reaches both, so
//! this reads the file again right before the rename. When somebody changed it, it
//! applies the change to what is there now. Only a change in the moment between
//! that read and the rename is lost.

use std::fs;
use std::io::{self, ErrorKind};
use std::path::Path;

use super::Volume;
use crate::error::{At, Error};

const TRIES: usize = 5;

/// A file, or nothing where there is none.
pub(super) fn read_if_there(path: &Path) -> io::Result<Option<Vec<u8>>> {
    match fs::read(path) {
        Ok(bytes) => Ok(Some(bytes)),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error),
    }
}

impl Volume {
    /// Reads a file, changes it, and writes it. The change gets the bytes, or
    /// nothing where there is no file, and returns the new ones, or nothing to
    /// leave the file as it is. It can run more than once. The result is what the
    /// file has in the end.
    pub fn update(
        &self,
        target: &Path,
        mut change: impl FnMut(Option<&[u8]>) -> Result<Option<Vec<u8>>, Error>,
    ) -> Result<Option<Vec<u8>>, Error> {
        let mut held = read_if_there(target).at(target)?;
        for _ in 0..TRIES {
            let Some(next) = change(held.as_deref())? else {
                return Ok(held);
            };
            if held.as_ref() == Some(&next) {
                return Ok(held);
            }
            let temporary = self.temporary(target);
            self.stage(&temporary, &next)?;
            let now = read_if_there(target)
                .at(target)
                .inspect_err(|_| self.clear(&temporary))?;
            if now == held {
                self.land(&temporary, target)
                    .inspect_err(|_| self.clear(&temporary))?;
                return Ok(Some(next));
            }
            self.remove_temporary(&temporary)?;
            held = now;
        }
        Err(Error::Raced(target.to_owned()))
    }

    /// [`Volume::update`] in a directory that may not be there yet.
    pub fn update_into(
        &self,
        directory: &Path,
        name: &str,
        change: impl FnMut(Option<&[u8]>) -> Result<Option<Vec<u8>>, Error>,
    ) -> Result<Option<Vec<u8>>, Error> {
        self.make_directory(directory)?;
        self.update(&directory.join(name), change)
    }
}
