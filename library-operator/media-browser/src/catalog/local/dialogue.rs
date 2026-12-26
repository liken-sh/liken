// Dialogue search over the catalog's replica. The catalog's `dialogue` rows
// say which text file each video has, the library volumes hold the files,
// and this source keeps an index of its own over them. No thread
// that does the work ever holds a frame: one keeps the index current, one
// for each library reads its files, and one answers what a person types.

use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use super::clock::Clock;
use super::updates::Shared;
use crate::catalog::Change;
use crate::catalog::dialogue::Heard;
use crate::catalog::dialogue::ask::Ask;

// The answer module: the thread that reads the index for the newest text.
mod answer;
// The keep module: the thread that reads the files and writes the index.
mod keep;
// The room module: how large the index may grow on the volume it shares.
mod room;
// The roots module: the threads that read the libraries' files.
mod roots;
// The titles module: the film or the episode behind each video that says
// a line.
mod titles;

/// Where the index is, and the volumes its text comes from.
#[derive(Debug, Clone)]
pub struct Dialogue {
    /// The index's file, which this screen owns.
    pub index: PathBuf,
    /// The library roots, each under the name the catalog gives it.
    pub roots: Vec<(String, PathBuf)>,
    /// The languages of the screen, the most preferred first, which choose
    /// between two texts of one video that say a line as well.
    pub languages: Vec<String>,
    /// The free space on its volume, in bytes, at which the index stops
    /// growing. The cache of scaled art writes to the same volume, and stops
    /// at the first write that fails. Below a quarter of this, the index is
    /// deleted.
    pub reserve: u64,
}

/// The free space an index leaves by default: 192 MiB. The operator keeps the
/// budget of the art cache below the size of its claim, and the index takes
/// what is left above this.
pub const RESERVE: u64 = 192 << 20;

// What the threads share.
struct Files {
    database: PathBuf,
    dialogue: Dialogue,
    // The free bytes of the index's volume, where it says.
    free: Box<dyn Fn() -> Option<u64> + Send + Sync>,
    // Whether a read found the index damaged, which the thread that writes
    // it answers by building it again.
    torn: AtomicBool,
}

/// The threads, as the source holds them.
pub(super) struct Threads {
    // The changes of the `dialogue` table. They are apart from the
    // catalog's own, because a row that names a text file changes nothing a
    // page draws and nothing the title index holds.
    changes: Arc<Shared>,
    asks: Arc<answer::Asks>,
}

impl Threads {
    /// Start them. `changes` is marked when a row of the `dialogue` table
    /// changes. `window` holds the waker of the browser's loop, which an
    /// answer wakes.
    pub fn start(
        database: PathBuf,
        dialogue: Dialogue,
        changes: Arc<Shared>,
        window: Arc<Shared>,
        clock: impl Clock + Clone,
    ) -> Self {
        let index = dialogue.index.clone();
        // The directory comes first, because the volume of a missing one does
        // not say what it has free.
        if let Some(directory) = index.parent()
            && let Err(error) = std::fs::create_dir_all(directory)
        {
            eprintln!(
                "media-browser: cannot make the directory of the dialogue index {}: {error}",
                directory.display()
            );
        }
        let files = Arc::new(Files {
            database,
            dialogue,
            free: Box::new(move || room::free(&index)),
            torn: AtomicBool::new(false),
        });
        let asks = Arc::new(answer::Asks::new(window));
        keep::follow(files.clone(), changes.clone(), clock.clone());
        answer::follow(files, asks.clone(), changes.clone(), clock);
        Self { changes, asks }
    }

    /// Look for this text, in place of the one before it.
    pub fn ask(&self, ask: Option<Ask>) {
        self.asks.ask(ask);
    }

    /// The newest answer, once.
    pub fn heard(&self) -> Option<Heard> {
        self.asks.heard()
    }
}

#[cfg(test)]
impl crate::catalog::local::LocalCatalog {
    // The changes of the `dialogue` table that this source has taken in.
    pub(in crate::catalog::local) fn dialogue_changes(&self) -> Arc<Shared> {
        let threads = self.dialogue.as_ref();
        threads
            .expect("the source searches dialogue")
            .changes
            .clone()
    }
}

impl Drop for Threads {
    fn drop(&mut self) {
        self.changes.halt();
        self.asks.halt();
    }
}

impl Files {
    // Say that a read found the index damaged, and wake the thread that
    // builds it.
    fn damaged(&self, changes: &Shared) {
        self.torn.store(true, Ordering::Release);
        changes.mark(Change::Catalog);
    }
}

#[cfg(test)]
mod tests;
