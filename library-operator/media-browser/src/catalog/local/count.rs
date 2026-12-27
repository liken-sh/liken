// The thread that counts the rows of one store's copy and compares them
// with the totals of the main copy. A count reads an index of every table,
// about 60 MB for a catalog of a million rows, so it runs off the frame
// thread at the lowest priority, and no more often than its pace allows.
//
// It counts when totals arrive. While this copy lacks rows, it counts again
// after the agent writes, which inotify reports on the write-ahead log:
// every commit goes there first, whichever table it changes. The follower of
// the store (`updates/socket.rs`) looks only at the tables that a page draws,
// and a source over a plain file has none. A copy that lacks nothing is not
// watched, and its thread sleeps until new totals arrive.
//
// The agent writes the log, waits for the disk, and only then shows the rows
// to a reader, and no event says when. So a count that came soon after a write
// can miss its rows, and the thread counts once more after its wait.

use std::cell::Cell;
use std::ffi::{OsStr, OsString};
use std::mem::MaybeUninit;
use std::os::fd::OwnedFd;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard};
use std::thread;
use std::time::{Duration, Instant};

use rusqlite::{Connection, OpenFlags};
use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};
use rustix::fs::inotify::{self, CreateFlags, ReadFlags, WatchFlags};
use rustix::io::Errno;

use crate::catalog::copy::{Compared, Rows, Store, WHOLE};
use crate::harness::Waker;

/// How long the thread leaves between two counts.
#[derive(Debug, Clone, Copy)]
pub(super) struct Pace {
    /// While the copy fills.
    pub filling: Duration,
    /// Once the copy is whole, or as good as whole.
    pub whole: Duration,
    /// The longest wait: of a copy that stopped filling, and of any copy
    /// while a film runs.
    pub longest: Duration,
    /// How long after a write a reader may still not see its rows.
    pub settle: Duration,
}

pub(super) const PACE: Pace = Pace {
    filling: Duration::from_secs(2),
    whole: Duration::from_secs(60),
    longest: Duration::from_secs(600),
    settle: Duration::from_secs(10),
};

impl Pace {
    // The wait after this count. A count that found the same rows as the
    // one before doubles the wait, so a copy that stalled costs little. A
    // file with none of the tables is one the agent did not set up yet.
    fn after(&self, wait: Duration, before: Option<&Compared>, now: &Compared) -> Duration {
        let usual = match now.share() {
            Some(share) if share < WHOLE => self.filling,
            None if now.0.is_empty() => self.filling,
            _ => self.whole,
        };
        match before == Some(now) && now.share() != Some(1.0) {
            true => (wait * 2).clamp(usual, self.longest),
            false => usual,
        }
    }
}

/// The thread, as the source holds it. A drop stops it.
pub(super) struct Counter {
    shared: Arc<Shared>,
}

struct Shared {
    state: Mutex<State>,
    // Written on every change of the state, so one poll waits for it and
    // for the agent's writes.
    signal: OwnedFd,
    wake: Waker,
}

#[derive(Default)]
struct State {
    totals: Option<Rows>,
    // Whether `totals` changed since the last count.
    fresh: bool,
    counted: Option<Compared>,
    // Whether a film runs, or is about to.
    busy: bool,
    stop: bool,
}

impl Counter {
    /// Start the thread over this file. It counts nothing until it knows
    /// the totals.
    pub fn start(store: Store, database: PathBuf, pace: Pace, wake: Waker) -> Option<Self> {
        let signal = match eventfd(0, EventfdFlags::CLOEXEC | EventfdFlags::NONBLOCK) {
            Ok(signal) => signal,
            Err(error) => {
                eprintln!("media-browser: cannot count the {}: {error}", store.word());
                return None;
            }
        };
        let shared = Arc::new(Shared {
            state: Mutex::default(),
            signal,
            wake,
        });
        let thread = Thread {
            shared: shared.clone(),
            store,
            database,
            pace,
        };
        thread::spawn(move || {
            // On Linux the priority is the calling thread's own.
            let _ = rustix::process::nice(19);
            thread.run();
        });
        Some(Self { shared })
    }

    /// Compare the copy with these totals from now on, or with nothing.
    pub fn expect(&self, totals: Option<Rows>) {
        self.shared.change(|state| {
            state.counted = None;
            state.fresh = totals.is_some();
            state.totals = totals;
        });
    }

    /// Whether a film runs. The thread then leaves the longest wait between
    /// two counts, so the player keeps the machine's cores and its disk.
    pub fn busy(&self, busy: bool) {
        if self.shared.state().busy != busy {
            self.shared.change(|state| state.busy = busy);
        }
    }

    /// The newest count, once.
    pub fn counted(&self) -> Option<Compared> {
        self.shared.state().counted.take()
    }
}

impl Drop for Counter {
    fn drop(&mut self) {
        self.shared.change(|state| state.stop = true);
    }
}

impl Shared {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(|held| held.into_inner())
    }

    fn change(&self, change: impl FnOnce(&mut State)) {
        change(&mut self.state());
        // A counter that is full is readable already.
        let _ = rustix::io::write(&self.signal, &1_u64.to_ne_bytes());
    }

    // Forget the changes signaled so far. The state is read after this, so
    // a change that lands in between is seen, and signaled once more.
    fn heard(&self) {
        let _ = rustix::io::read(&self.signal, &mut [0_u8; 8]);
    }
}

struct Thread {
    shared: Arc<Shared>,
    store: Store,
    database: PathBuf,
    pace: Pace,
}

impl Thread {
    fn run(&self) {
        let mut last = None;
        let mut wait = Duration::ZERO;
        let mut before: Option<Compared> = None;
        let mut writes: Option<Writes> = None;
        // Whether the next count waits for a write. It does while rows are
        // missing or the file did not read.
        let mut follows = false;
        let mut blind = false;
        while let Some(totals) = self.due(last, wait, writes.as_ref(), follows) {
            // The watch opens, and forgets the writes so far, before the
            // count, so a write that the count misses starts the next one.
            if writes.is_none() {
                writes = self.watch(blind);
                blind = writes.is_none();
            }
            if let Some(writes) = &writes {
                writes.pending();
            }
            let counted = count(&self.database, &totals);
            last = Some(Instant::now());
            match counted {
                Ok(held) => {
                    let now = Compared::new(&held, &totals);
                    wait = self.pace.after(wait, before.as_ref(), &now);
                    follows = now.share() != Some(1.0);
                    if !follows {
                        writes = None;
                    }
                    self.deliver(&totals, &now);
                    before = Some(now);
                }
                // A file that is not there yet arrives with a write.
                Err(error) => {
                    eprintln!(
                        "media-browser: cannot count the rows of the {}: {error}",
                        self.store.word()
                    );
                    wait = (wait * 2).clamp(self.pace.filling, self.pace.longest);
                    follows = true;
                }
            }
        }
    }

    // Keep the count and wake the loop, unless other totals arrived while
    // it ran.
    fn deliver(&self, totals: &Rows, now: &Compared) {
        {
            let mut state = self.shared.state();
            if state.totals.as_ref() != Some(totals) {
                return;
            }
            state.counted = Some(now.clone());
        }
        (self.shared.wake)();
    }

    // Wait until a count is due, and answer the totals to compare with, or
    // nothing where the source stopped. A count is due when the totals or
    // the file changed since the last one, and the wait has passed.
    //
    // A copy that needs the watch and has none counts when the wait is over,
    // changed or not. That covers one failure: inotify refused the watch,
    // because the machine is out of watches or the directory is not there
    // yet. No event would then say that rows arrived. A copy whose last count
    // came within `settle` of a write counts once more too.
    fn due(
        &self,
        last: Option<Instant>,
        wait: Duration,
        writes: Option<&Writes>,
        follows: bool,
    ) -> Option<Rows> {
        let mut wrote = follows
            && writes.is_none_or(|writes| {
                last.is_some_and(|last| last.duration_since(writes.last.get()) < self.pace.settle)
            });
        loop {
            self.shared.heard();
            let busy = {
                let mut state = self.shared.state();
                if state.stop {
                    return None;
                }
                let wait = match state.busy {
                    true => self.pace.longest,
                    false => wait,
                };
                let left = last.map_or(Duration::ZERO, |last| wait.saturating_sub(last.elapsed()));
                let changed = state.fresh || wrote;
                if let Some(totals) = state.totals.clone().filter(|_| changed) {
                    if left.is_zero() {
                        state.fresh = false;
                        return Some(totals);
                    }
                    Some(left)
                } else {
                    None
                }
            };
            // Before the wait has passed, only the signal ends the sleep,
            // so an agent that writes all the time wakes nothing.
            let followed = writes.filter(|_| busy.is_none());
            self.sleep(busy, followed);
            wrote |= followed.is_some_and(Writes::pending);
        }
    }

    // Sleep until the state changes, the agent writes, or the time is up.
    fn sleep(&self, time: Option<Duration>, writes: Option<&Writes>) {
        let mut waits = vec![PollFd::new(&self.shared.signal, PollFlags::IN)];
        if let Some(writes) = writes {
            waits.push(PollFd::new(&writes.events, PollFlags::IN));
        }
        let time = time.map(|time| Timespec {
            tv_sec: time.as_secs() as i64,
            tv_nsec: i64::from(time.subsec_nanos()),
        });
        // An interrupted poll goes around the caller's loop once more.
        let _ = poll(&mut waits, time.as_ref());
    }

    // The watch, or nothing where inotify refused it. Only the first refusal
    // in a row writes a line.
    fn watch(&self, refused: bool) -> Option<Writes> {
        Writes::follow(&self.database)
            .inspect_err(|error| {
                if !refused {
                    eprintln!(
                        "media-browser: the directory of the {} could not be watched: {error}",
                        self.store.word()
                    );
                }
            })
            .ok()
    }
}

// The agent's writes to one database, as inotify reports them.
struct Writes {
    // When the last write was heard, or the watch opened.
    last: Cell<Instant>,
    events: OwnedFd,
    log: OsString,
    database: OsString,
}

impl Writes {
    // The watch is on the directory, because the file and its log can be
    // made after it.
    fn follow(database: &Path) -> rustix::io::Result<Self> {
        let events = inotify::init(CreateFlags::CLOEXEC | CreateFlags::NONBLOCK)?;
        let directory = database
            .parent()
            .filter(|parent| !parent.as_os_str().is_empty())
            .unwrap_or(Path::new("."));
        inotify::add_watch(
            &events,
            directory,
            WatchFlags::MODIFY | WatchFlags::CREATE | WatchFlags::MOVED_TO | WatchFlags::ONLYDIR,
        )?;
        let database = database.file_name().unwrap_or_default().to_os_string();
        let mut log = database.clone().into_vec();
        log.extend_from_slice(b"-wal");
        Ok(Self {
            last: Cell::new(Instant::now()),
            events,
            log: OsString::from_vec(log),
            database,
        })
    }

    // Take every event that waits, and answer whether one of them is a
    // write to the store. The other files of the directory do not count.
    // One of them is the shared memory file, which a count touches itself.
    fn pending(&self) -> bool {
        let mut buffer = [MaybeUninit::<u8>::uninit(); 4096];
        let mut events = inotify::Reader::new(&self.events, &mut buffer);
        let mut wrote = false;
        loop {
            match events.next() {
                Ok(event) => {
                    // A read-only connection can make the log and never
                    // writes to it.
                    let made = event
                        .events()
                        .intersects(ReadFlags::CREATE | ReadFlags::MOVED_TO);
                    let name = event
                        .file_name()
                        .map(|name| OsStr::from_bytes(name.to_bytes()));
                    wrote |= name == Some(&self.database)
                        || (name == Some(&self.log) && !made)
                        || event.events().contains(ReadFlags::QUEUE_OVERFLOW);
                }
                Err(Errno::INTR) => {}
                // Nothing waits any more.
                Err(_) => {
                    if wrote {
                        self.last.set(Instant::now());
                    }
                    return wrote;
                }
            }
        }
    }
}

// Count the tables that the totals name and this file has. Each count is a
// read of its own, so none holds the log back from the agent's checkpoint
// for long. A name reaches the SQL text only after the file's own schema
// has it, and quoted.
fn count(database: &Path, totals: &Rows) -> rusqlite::Result<Rows> {
    let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
    let connection = Connection::open_with_flags(database, flags)?;
    let tables = connection
        .prepare("SELECT name FROM sqlite_schema WHERE type = 'table'")?
        .query_map([], |row| row.get::<_, String>(0))?
        .collect::<rusqlite::Result<Vec<String>>>()?;
    tables
        .into_iter()
        .filter(|table| totals.contains_key(table))
        .map(|table| {
            let sql = format!("SELECT COUNT(*) FROM \"{}\"", table.replace('"', "\"\""));
            let rows: i64 = connection.query_row(&sql, [], |row| row.get(0))?;
            Ok((table, rows.max(0) as u64))
        })
        .collect()
}

#[cfg(test)]
mod tests;
