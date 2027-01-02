//! Whole directories, for a tool that writes many files.

use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

use super::owner::adopt_tree_owner;
use super::{Volume, directory_of, sync};
use crate::error::{At, Error};

impl Volume {
    /// Makes an empty temporary directory for a target. What an earlier run left
    /// in it goes away first.
    pub fn stage_tree(&self, target: &Path) -> Result<PathBuf, Error> {
        let staging = self.temporary(target);
        self.remove_temporary_tree(&staging)?;
        self.make_directory(&staging)?;
        Ok(staging)
    }

    /// Lands the directory of [`Volume::stage_tree`] where there is no target, and
    /// says whether it did. It removes the temporary directory otherwise.
    pub fn create_tree(&self, target: &Path) -> Result<bool, Error> {
        let staging = self.temporary(target);
        // A rename would take the place of an empty directory.
        match fs::symlink_metadata(target) {
            Ok(_) => return self.remove_temporary_tree(&staging).map(|()| false),
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => return Err(Error::io(target, error)),
        }
        self.finish_tree(&staging, target)?;
        fs::rename(&staging, target)
            .at(target)
            .inspect_err(|_| self.clear_tree(&staging))?;
        Ok(true)
    }

    /// Gives a temporary directory its owner, and waits until the disk has it.
    pub(super) fn finish_tree(&self, staging: &Path, target: &Path) -> Result<(), Error> {
        adopt_tree_owner(staging, directory_of(target));
        sync_tree(staging).inspect_err(|_| self.clear_tree(staging))
    }

    pub(super) fn clear_tree(&self, staging: &Path) {
        let _ = self.remove_temporary_tree(staging);
    }
}

// The files first, and then the directory that names them.
fn sync_tree(directory: &Path) -> Result<(), Error> {
    for entry in fs::read_dir(directory).at(directory)? {
        let entry = entry.at(directory)?;
        let path = entry.path();
        if entry.file_type().at(&path)?.is_dir() {
            sync_tree(&path)?;
        } else {
            sync(&path)?;
        }
    }
    sync(directory)
}
