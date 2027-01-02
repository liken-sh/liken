//! Replaces an output that was made for another file than the one that is there
//! now.

use std::fs::{self, Metadata};
use std::io::ErrorKind;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use super::Volume;
use crate::error::{At, Error};
use crate::names::{self, TRICKPLAY};
use crate::time::Time;

const THUMBNAIL: &str = "-thumb.jpg";

impl Volume {
    /// Writes the thumbnail of an episode, in place of one from before this
    /// second, which shows an earlier file. A later one was made for this file,
    /// and it stays. It says whether it wrote the file.
    pub fn replace_earlier_file(
        &self,
        target: &Path,
        bytes: &[u8],
        before: i64,
    ) -> Result<bool, Error> {
        if !names::base(target).ends_with(THUMBNAIL) {
            let why = format!("its name does not end in {THUMBNAIL}");
            return Err(Error::refused("replace", target, why));
        }
        self.replace_if(target, bytes, |found| found.mtime() < before)
    }

    /// Writes an image that a fact wrote before, and that is as the fact left it
    /// at that time. An image that somebody changed since stays. It says whether
    /// it wrote the file.
    pub fn replace_own_file(
        &self,
        target: &Path,
        bytes: &[u8],
        written: Time,
    ) -> Result<bool, Error> {
        self.replace_if(target, bytes, |found| found.mtime() <= written.unix())
    }

    fn replace_if(
        &self,
        target: &Path,
        bytes: &[u8],
        is_replaced: impl FnOnce(&Metadata) -> bool,
    ) -> Result<bool, Error> {
        match fs::symlink_metadata(target) {
            Err(error) if error.kind() == ErrorKind::NotFound => self.create_once(target, bytes),
            Err(error) => Err(Error::io(target, error)),
            Ok(found) if found.is_file() && is_replaced(&found) => {
                self.write(target, bytes).map(|()| true)
            }
            Ok(_) => Ok(false),
        }
    }

    /// Lands the tiles of [`Volume::stage_tree`], in place of a directory from
    /// before this second, which shows an earlier file. A later directory stays,
    /// and the temporary one goes away. It says whether it landed the tiles.
    ///
    /// The earlier directory gets a temporary name until the new one is there, so
    /// there are whole tiles under the name at any time, except between two
    /// renames.
    pub fn replace_earlier_tree(&self, target: &Path, before: i64) -> Result<bool, Error> {
        if !names::is_trickplay(&names::base(target)) {
            let why = format!("it is no {TRICKPLAY} directory");
            return Err(Error::refused("replace", target, why));
        }
        let staging = self.temporary(target);
        let found = match fs::symlink_metadata(target) {
            Err(error) if error.kind() == ErrorKind::NotFound => return self.create_tree(target),
            found => found.at(target)?,
        };
        if !found.is_dir() || found.mtime() >= before {
            return self.remove_temporary_tree(&staging).map(|()| false);
        }
        self.finish_tree(&staging, target)?;
        let earlier = self.temporary(&names::beside(target, "", ".earlier"));
        self.remove_temporary_tree(&earlier)?;
        fs::rename(target, &earlier)
            .at(target)
            .inspect_err(|_| self.clear_tree(&staging))?;
        if let Err(error) = fs::rename(&staging, target) {
            let _ = fs::rename(&earlier, target);
            self.clear_tree(&staging);
            return Err(Error::io(target, error));
        }
        self.remove_temporary_tree(&earlier).map(|()| true)
    }
}
