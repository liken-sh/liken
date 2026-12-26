// What a source learns of the changes to its files between two reads. A change
// of the catalog is one flag. A change of the progress store names a play, or
// the press of a recommendation, so the browser reads again what that play or
// that press changed and nothing else. `socket.rs` has the threads that find
// the changes. A source without them reads its files as they are.

use std::collections::{BTreeMap, BTreeSet};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Condvar, Mutex};
use std::time::Duration;

use super::clock::Clock;
use crate::catalog::Change;
use crate::catalog::recommend::Press;
use crate::harness::Waker;

// The read timeout bounds one read of a socket. On a quiet one it is how often
// the thread looks at the stop flag, and it says nothing about liveness.
const READ_TIMEOUT: Duration = Duration::from_secs(30);
const BACKOFF_FLOOR: Duration = Duration::from_millis(250);
const BACKOFF_CEILING: Duration = Duration::from_secs(5);

// The one changed flag and the one waker that the followers share
// with the source, plus the revision and the signal the search index's
// build thread waits on. The browser clears `changed` when it re-reads,
// so the build thread cannot share that flag without one side losing a
// change. A count of changes lets the build thread compare against the
// revision it last built, and the condvar wakes it on each change. A
// follower that backs off sleeps on the same signal, so a halt ends its
// pause too.
pub(super) struct Shared {
    pub changed: AtomicBool,
    // The progress store's own flag, apart from the catalog's. It marks a
    // change that can be of any play: another copy of the store, or a file
    // that could not be read. The browser then reads every progress it draws.
    pub progressed: AtomicBool,
    pub observed: Mutex<crate::catalog::progress::Version>,
    // The plays the progress store named since the browser last asked,
    // each with the people a delete on `play_people` took off it.
    pub touched: Mutex<BTreeMap<String, BTreeSet<String>>>,
    // The presses the progress store named since the browser last
    // asked, each with the people of the rows that changed.
    pub recommended: Mutex<BTreeMap<String, BTreeSet<String>>>,
    // The presses the browser sent that its copy of the store does not have
    // yet. The reader thread's source reads a page with them too.
    pub presses: Mutex<Vec<Press>>,
    pub wake: Mutex<Option<Waker>>,
    pub stop: AtomicBool,
    pub revision: Mutex<u64>,
    pub signal: Condvar,
}

impl Default for Shared {
    fn default() -> Self {
        Self {
            changed: AtomicBool::new(false),
            progressed: AtomicBool::new(false),
            observed: Mutex::default(),
            touched: Mutex::new(BTreeMap::new()),
            recommended: Mutex::default(),
            presses: Mutex::default(),
            wake: Mutex::new(None),
            stop: AtomicBool::new(false),
            revision: Mutex::new(0),
            signal: Condvar::new(),
        }
    }
}

impl Shared {
    pub(super) fn stopping(&self) -> bool {
        self.stop.load(Ordering::Acquire)
    }

    // Raise the stop flag and wake every waiting thread, so a dropped
    // source ends its build thread and its backing-off followers now. A
    // waiting thread reads the flag and then sleeps with the revision
    // lock held between the two, so the notify waits for that lock. Without it, a halt that lands
    // between the read and the sleep wakes nobody, and the thread sleeps
    // on with no change to come.
    pub(super) fn halt(&self) {
        self.stop.store(true, Ordering::Release);
        drop(
            self.revision
                .lock()
                .unwrap_or_else(|held| held.into_inner()),
        );
        self.signal.notify_all();
    }

    // The flag is set before the waker fires, so a woken loop always
    // reads changed as true.
    // The mark names its kind, which says which of the two stores changed.
    pub(super) fn mark(&self, change: Change) {
        self.raise(change, true);
    }

    // `indexed` is whether the title index holds anything of the table that
    // changed. Without it the browser reads its page again and the index
    // stands.
    fn raise(&self, change: Change, indexed: bool) {
        if change.catalog() {
            self.changed.store(true, Ordering::Release);
        }
        if change.progress() {
            self.progressed.store(true, Ordering::Release);
        }
        // Only a change to a table the search index is built over moves the
        // revision. A progress row holds nothing it indexes.
        if change.catalog() && indexed {
            *self
                .revision
                .lock()
                .unwrap_or_else(|held| held.into_inner()) += 1;
            self.signal.notify_all();
        }
        let wake = self.wake.lock().unwrap().clone();
        if let Some(wake) = wake {
            wake();
        }
    }
}

impl Shared {
    fn name(&self, row: Row) {
        match row {
            Row::Play { play, removed } => self.touch(play, removed),
            Row::Press { press, people } => self.touch_press(press, people),
        }
    }

    // Keep one play the progress store named, and the person a delete took
    // off it, then wake the loop.
    pub(super) fn touch(&self, play: String, removed: Option<String>) {
        self.keep(&self.touched, play, removed);
    }

    // Keep one press the progress store named, and the people of the
    // row that changed, then wake the loop.
    pub(super) fn touch_press(&self, press: String, people: Vec<String>) {
        self.keep(&self.recommended, press, people);
    }

    // The name is kept before the waker fires, so a woken loop always finds
    // it.
    fn keep(
        &self,
        names: &Mutex<BTreeMap<String, BTreeSet<String>>>,
        name: String,
        people: impl IntoIterator<Item = String>,
    ) {
        names
            .lock()
            .unwrap_or_else(|held| held.into_inner())
            .entry(name)
            .or_default()
            .extend(people);
        let wake = self.wake.lock().unwrap().clone();
        if let Some(wake) = wake {
            wake();
        }
    }

    // Take every play kept since the last call.
    pub(super) fn take_touched(&self) -> BTreeMap<String, BTreeSet<String>> {
        std::mem::take(&mut *self.touched.lock().unwrap_or_else(|held| held.into_inner()))
    }

    // Take every press kept since the last call.
    pub(super) fn take_recommended(&self) -> BTreeMap<String, BTreeSet<String>> {
        std::mem::take(
            &mut *self
                .recommended
                .lock()
                .unwrap_or_else(|held| held.into_inner()),
        )
    }
}

// What one change of a progress table names.
#[derive(Debug, PartialEq, Eq)]
enum Row {
    // A play, and the person a delete on `play_people` took off it.
    Play {
        play: String,
        removed: Option<String>,
    },
    // The press of a recommendation, and the two people of the row of
    // `recommendation_people` that changed. The key has both, so a row that
    // is deleted still says whose screens it changes.
    Press {
        press: String,
        people: Vec<String>,
    },
}

impl Row {
    // The row of one key, which begins with the play or the press.
    fn of(table: &str, deleted: bool, key: Vec<String>) -> Option<Self> {
        let mut key = key.into_iter();
        let name = key.next()?;
        if table.starts_with("recommendation") {
            return Some(Row::Press {
                press: name,
                people: key.collect(),
            });
        }
        Some(Row::Play {
            play: name,
            removed: key.next().filter(|_| deleted && table == "play_people"),
        })
    }
}

// Whether the title index holds anything of this table. A theme of a title
// is a list on the home page, and no search reads it.
fn indexed(table: &str) -> bool {
    table != "themes"
}

// The pause sleeps on the signal a halt raises, so a dropped source ends
// a backing-off thread at once, and a thread that waits out its backoff
// wakes at its end and not before. A change of the other store raises the
// same signal, and the thread sleeps again until its deadline.
fn pause(shared: &Shared, backoff: Duration, clock: &mut impl Clock) {
    let deadline = clock.now() + backoff;
    let mut revision = shared
        .revision
        .lock()
        .unwrap_or_else(|held| held.into_inner());
    while !shared.stopping() {
        let now = clock.now();
        if now >= deadline {
            return;
        }
        revision = clock.wait(shared, revision, Some(deadline - now));
    }
}

pub(super) mod socket;

#[cfg(test)]
mod tests;
