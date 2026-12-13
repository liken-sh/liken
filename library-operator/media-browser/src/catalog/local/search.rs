// The search index over the agent's replica. The local catalog builds the
// index, because it already reads the replica and follows the updates
// feed, so the signal that a row changed is the signal to build again.
// The build runs on a thread of its own with a read-only connection of
// its own, never on the frame, and a `Search` answers an empty wall
// until the first build lands.

use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use rusqlite::{Connection, OpenFlags};

use super::clock::Clock;
use super::updates::Shared;
use crate::catalog::Slot;
use crate::catalog::search::Index;

// The one read that builds an index off the replica.
pub(super) mod read;

/// How long the updates feed must be quiet before a build starts. A scan
/// writes thousands of rows and the feed signals each one, so a build
/// per signal would hold the CPU for the length of the scan. Two seconds
/// of quiet turns a burst into one build.
pub const QUIET: Duration = Duration::from_secs(2);

/// The index as the frame reads it and the build thread replaces it. The
/// frame's source and its `reader()` are two sources over one replica,
/// and both hold one shelf so one build serves both.
#[derive(Debug, Default)]
pub struct Shelf {
    index: Mutex<Option<Arc<Index>>>,
    #[cfg(test)]
    published: std::sync::Condvar,
}

impl Shelf {
    /// The ranked hits for this text, or nothing until the first build
    /// lands.
    pub fn find(&self, text: &str) -> Vec<Slot> {
        let index = self.held();
        index.map_or_else(Vec::new, |index| index.find(text))
    }

    /// The index as it stands, or nothing before the first build.
    pub fn held(&self) -> Option<Arc<Index>> {
        self.lock().clone()
    }

    fn put(&self, index: Index) {
        *self.lock() = Some(Arc::new(index));
        #[cfg(test)]
        self.published.notify_all();
    }

    // The first build may finish before the test starts listening. A new
    // index replaces the Arc, so the same check covers the second build.
    #[cfg(test)]
    pub(super) fn wait_for_build(&self, previous: Option<&Arc<Index>>) -> Arc<Index> {
        let (index, timeout) = self
            .published
            .wait_timeout_while(self.lock(), Duration::from_secs(5), |index| {
                index
                    .as_ref()
                    .is_none_or(|current| previous.is_some_and(|old| Arc::ptr_eq(current, old)))
            })
            .unwrap();
        assert!(!timeout.timed_out(), "search index was not published");
        index.clone().unwrap()
    }

    fn lock(&self) -> std::sync::MutexGuard<'_, Option<Arc<Index>>> {
        self.index.lock().unwrap()
    }
}

/// Build the index now, and again after every change followed by `QUIET`
/// with no further change. The thread runs until the shared state is
/// halted, which the source's `Drop` does.
pub fn follow(shelf: Arc<Shelf>, shared: Arc<Shared>, database: PathBuf, mut clock: impl Clock) {
    thread::spawn(move || {
        let mut built = 0;
        loop {
            if let Some(index) = read(&database) {
                shelf.put(index);
            }
            match wait(&shared, built, &mut clock) {
                Some(revision) => built = revision,
                None => return,
            }
        }
    });
}

// One build off a read-only connection of its own. A replica that is
// not there yet, or a read that fails, builds nothing and keeps the
// index that stands; the failure is logged because nothing else reports
// it, and a search that answers nothing looks the same either way.
fn read(database: &Path) -> Option<Index> {
    let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
    let connection = Connection::open_with_flags(database, flags)
        .inspect_err(|error| {
            eprintln!(
                "media-browser: cannot open the catalog {} to index it: {error}",
                database.display()
            );
        })
        .ok()?;
    read::index(&connection)
        .inspect_err(|error| eprintln!("media-browser: cannot index the catalog: {error}"))
        .ok()
}

// Wait for a change past the last build, then for the quiet period. The
// answer is the revision the next build covers, or nothing when the
// source stopped.
//
// The thread sleeps on the signal alone. A change and a stop both notify
// it, so it wakes for the event it waits for and at no other time. A
// timed poll of the stop flag woke it twenty times a second on a screen
// at rest, for a flag that changes once in the life of the process.
fn wait(shared: &Shared, built: u64, clock: &mut impl Clock) -> Option<u64> {
    let mut revision = shared.revision.lock().unwrap();
    while !shared.stopping() && *revision <= built {
        revision = clock.wait(shared, revision, None);
    }
    // Every further change moves the deadline out again, so a scan that
    // signals every few hundred milliseconds gets one build at its end.
    let mut deadline = clock.now() + QUIET;
    loop {
        if shared.stopping() {
            return None;
        }
        let mark = *revision;
        let now = clock.now();
        if now >= deadline {
            return Some(mark);
        }
        revision = clock.wait(shared, revision, Some(deadline - now));
        if *revision != mark {
            deadline = clock.now() + QUIET;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::clock::Manual;
    use super::*;
    use crate::catalog::Change;

    #[test]
    fn a_shelf_with_no_index_answers_nothing() {
        let shelf = Shelf::default();
        assert!(shelf.find("gullwing").is_empty());
        assert!(shelf.held().is_none());
    }

    #[test]
    fn a_change_rebuilds_only_after_the_feed_falls_quiet() {
        let shared = Shared::default();
        shared.mark(Change::Catalog);
        let mut clock = Manual::new();
        assert_eq!(wait(&shared, 0, &mut clock), Some(1));
        assert_eq!(clock.elapsed(), QUIET);
    }

    #[test]
    fn a_further_change_puts_the_quiet_period_out_again() {
        let shared = Shared::default();
        shared.mark(Change::Catalog);
        let mut clock = Manual::changing_after(QUIET / 2);
        assert_eq!(wait(&shared, 0, &mut clock), Some(2));
        assert_eq!(clock.elapsed(), QUIET + QUIET / 2);
    }

    #[test]
    fn a_stopped_source_ends_the_wait() {
        let shared = Shared::default();
        let mut clock = Manual::stopping_after(QUIET / 4);
        assert_eq!(wait(&shared, 0, &mut clock), None);
        assert_eq!(clock.elapsed(), QUIET / 4);
    }

    #[test]
    fn a_stop_during_the_quiet_period_ends_the_wait() {
        let shared = Shared::default();
        shared.mark(Change::Catalog);
        let mut clock = Manual::stopping_after(QUIET / 4);
        assert_eq!(wait(&shared, 0, &mut clock), None);
        assert_eq!(clock.elapsed(), QUIET / 4);
    }

    #[test]
    fn a_catalog_that_is_not_there_indexes_as_nothing() {
        assert!(read(Path::new("/nonexistent/catalog.db")).is_none());
    }
}
