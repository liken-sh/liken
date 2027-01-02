//! Removes what the walk found to remove. The walk has the volume read-only, so it only notes each
//! file. Every remove looks again whether the file is one that may go.

use std::path::{Component, Path};

use volume::Error;

use super::Close;
use crate::notes::{self, Left, ORPHANS, PARTIALS};
use crate::opaque::opaque_path;
use crate::phases::Board;

/// What became of the files of a note.
#[derive(Default)]
struct Tally {
    outputs: usize,
    temporaries: usize,
    kept: usize,
    refused: usize,
}

impl Tally {
    /// Counts one file, and says whether it is gone.
    fn take(&mut self, removed: Result<bool, Error>) -> bool {
        match removed {
            Ok(true) => return true,
            Err(error) if !error.not_found() => self.refused += 1,
            // The video came back, or another Job was first.
            _ => self.kept += 1,
        }
        false
    }
}

impl Close<'_> {
    /// A file that stays costs only its space, and the next walk finds it again. So nothing here
    /// fails the run.
    pub(super) fn remove_leftovers(&self) {
        if let Some(board) = &self.board {
            self.remove_partials(board);
            self.remove_orphans(board);
        }
        // The ledgers of a title are in the folder of the title, and the root is no title.
        match self.volume().remove_root_liken(&self.root) {
            Ok(false) => {}
            Ok(true) => self.log.line(
                "removed the files of the .liken directory at the library root and kept the titles \
                 model, because the root holds no title",
            ),
            Err(error) => self.log.line(&format!(
                "could not clear the .liken directory at the library root: {error}"
            )),
        }
    }

    fn remove_partials(&self, board: &Board) {
        let partials: Vec<String> = match notes::read(board, PARTIALS) {
            Ok(partials) => partials.unwrap_or_default(),
            Err(error) => {
                return self.log.line(&format!(
                    "could not read the stale partial files the scan found: {error}"
                ));
            }
        };
        for partial in partials {
            let path = self.root.join(&partial);
            let told = opaque_path(&self.root.to_string_lossy(), &path.to_string_lossy());
            if !is_below(&partial) {
                self.log.line(&format!(
                    "refusing to remove {told}: it is outside the root"
                ));
                continue;
            }
            match self.volume().remove_stale_partial(&path, self.now()) {
                Ok(true) => self.log.line(&format!(
                    "removed the stale partial file {told}, which no writer had changed for 24h0m0s"
                )),
                Err(error) if !error.not_found() => self.log.line(&format!(
                    "could not remove the stale partial file {told}: {error}"
                )),
                _ => {}
            }
        }
    }

    fn remove_orphans(&self, board: &Board) {
        let left: Left = match notes::read(board, ORPHANS) {
            Ok(Some(left)) => left,
            Ok(None) => return,
            Err(error) => {
                return self.log.line(&format!(
                    "could not read the outputs of gone videos the scan found: {error}"
                ));
            }
        };
        let (volume, mut tally) = (self.volume(), Tally::default());
        for output in left.outputs {
            let removed = match (volume::Kind::named(&self.kind), output.orphan()) {
                (Some(kind), Some(orphan)) => volume.remove_orphan(&self.root, kind, &orphan),
                _ => Err(Error::other("nothing removes an output of this kind")),
            };
            tally.outputs += usize::from(tally.take(removed));
        }
        for temporary in left.temporaries {
            let removed = if is_below(&temporary) {
                volume.remove_stale_temporary(&self.root.join(&temporary), self.now())
            } else {
                Err(Error::other("it is outside the root"))
            };
            tally.temporaries += usize::from(tally.take(removed));
        }
        self.log.line(&format!(
            "removed {} outputs of gone videos and {} stale temporaries, kept {}, and could not \
             remove {}",
            tally.outputs, tally.temporaries, tally.kept, tally.refused
        ));
    }
}

/// Whether a path is below the folder that it is joined to. An empty one is that folder.
fn is_below(path: &str) -> bool {
    let mut depth = 0_usize;
    for part in Path::new(path).components() {
        depth = match part {
            Component::Normal(_) => depth + 1,
            Component::CurDir => depth,
            Component::ParentDir if depth > 0 => depth - 1,
            _ => return false,
        };
    }
    !path.is_empty()
}

#[cfg(test)]
mod tests;
