// The thread that keeps the index current. It compares the catalog's rows
// with what the index holds, has the files that differ read, and writes
// them in small commits, so a search reads the first films while the rest
// are still being read.

use std::collections::{HashMap, HashSet};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::Ordering;
use std::thread;
use std::time::{Duration, Instant};

use rusqlite::{Connection, OpenFlags};

use super::Files;
use super::room::{Room, Volume};
use super::roots::{self, Job, Reading, Roots};
use crate::catalog::dialogue::index::{self, Index, Key, Video};
use crate::catalog::dialogue::srt::Line;
use crate::catalog::local::clock::Clock;
use crate::catalog::local::collect;
use crate::catalog::local::updates::Shared;
use crate::metrics::record_dialogue_index;

// How long the rows must be quiet before a pass, and how long a pass
// waits at most. An operator that extracts text names one more video every
// few seconds for hours, so a pass that waited for quiet alone would never
// come.
const QUIET: Duration = Duration::from_secs(2);
const LONGEST: Duration = Duration::from_secs(30);

// How long the first retry waits, and the longest one. No event says that
// a volume came back or that its server shows a file's new bytes, so a
// timer is the only way to find out. Each pass that leaves something out
// doubles the wait.
const RETRY: Duration = Duration::from_secs(60);
const RETRY_CEILING: Duration = Duration::from_secs(60 * 60);

// How often the free space of the index's volume is read between passes.
// Nothing tells a program that a volume fills, and a catalog can grow with
// no new row of dialogue. The read is one system call.
pub(super) const LOOK: Duration = Duration::from_secs(60);

// How long a catalog can be taken for a copy that is still filling. A first
// sync of a large catalog takes minutes.
pub(super) const FILLING: Duration = Duration::from_secs(30 * 60);

// How many videos one commit holds, and how many bytes of their files,
// which together bound the memory of a pass and what a stop loses.
const BATCH: usize = 32;
const BATCH_BYTES: usize = 4 << 20;

/// How a pass ended.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Pass {
    /// The index holds every text the catalog names.
    Done,
    /// Some text could not be read, or there was no room for it.
    Pending,
}

/// The thread's own state from one pass to the next.
pub(super) struct Keeper {
    files: Arc<Files>,
    shared: Arc<Shared>,
    volume: Volume,
    roots: Roots,
    // When the catalog was first taken for a copy that is still filling.
    thin: Option<Instant>,
}

pub(super) fn follow(files: Arc<Files>, shared: Arc<Shared>, mut clock: impl Clock) {
    thread::spawn(move || {
        // Reading and folding a library's text takes minutes of one core.
        // On Linux the priority is the calling thread's own, so the frame
        // keeps its share of a small machine.
        let _ = rustix::process::nice(19);
        let mut keeper = Keeper::new(files, shared.clone(), roots::PATIENCE);
        let mut seen = 0;
        let mut retry = RETRY;
        loop {
            let ended = keeper.pass(clock.now()).unwrap_or_else(|error| {
                eprintln!("media-browser: cannot index the dialogue: {error}");
                Pass::Pending
            });
            let due = match ended {
                Pass::Done => None,
                Pass::Pending => Some(clock.now() + retry),
            };
            let Some(revision) = idle(&mut keeper, seen, due, &mut clock) else {
                return;
            };
            retry = match revision == seen && ended == Pass::Pending {
                true => (retry * 2).min(RETRY_CEILING),
                false => RETRY,
            };
            seen = revision;
        }
    });
}

// Wait for the next pass, and look at the free space on the way. An index
// that stopped or was deleted for its space gets a pass as soon as a look
// finds room, because the next retry can be an hour away.
pub(super) fn idle(
    keeper: &mut Keeper,
    seen: u64,
    due: Option<Instant>,
    clock: &mut impl Clock,
) -> Option<u64> {
    let shared = keeper.shared.clone();
    loop {
        let left = due.map(|due| due.saturating_duration_since(clock.now()));
        let revision = rest(&shared, seen, Some(left.unwrap_or(LOOK).min(LOOK)), clock)?;
        if revision != seen || due.is_some_and(|due| due <= clock.now()) {
            return Some(revision);
        }
        let before = keeper.volume.room();
        if keeper.look() == Room::Ample && before != Room::Ample {
            return Some(revision);
        }
    }
}

// Wait for the next pass: a change and the quiet after it, or the retry
// where one is due. The answer is the revision the pass covers, or nothing
// where the source stopped.
fn rest(
    shared: &Shared,
    seen: u64,
    retry: Option<Duration>,
    clock: &mut impl Clock,
) -> Option<u64> {
    let due = retry.map(|retry| clock.now() + retry);
    let mut revision = shared.revision.lock().unwrap();
    while *revision == seen {
        if shared.stopping() {
            return None;
        }
        let left = due.map(|due| due.saturating_duration_since(clock.now()));
        if left.is_some_and(|left| left.is_zero()) {
            return Some(seen);
        }
        revision = clock.wait(shared, revision, left);
    }
    let latest = clock.now() + LONGEST;
    let mut quiet = clock.now() + QUIET;
    loop {
        if shared.stopping() {
            return None;
        }
        let (mark, now) = (*revision, clock.now());
        let until = quiet.min(latest);
        if now >= until {
            return Some(mark);
        }
        revision = clock.wait(shared, revision, Some(until - now));
        if *revision != mark {
            quiet = clock.now() + QUIET;
        }
    }
}

impl Keeper {
    pub fn new(files: Arc<Files>, shared: Arc<Shared>, patience: Duration) -> Self {
        Self {
            volume: Volume::new(files.dialogue.reserve),
            roots: Roots::new(patience, shared.clone()),
            thin: None,
            files,
            shared,
        }
    }

    // One pass over the rows. An index that turns out to be damaged on the
    // way is removed, and the pass runs again over an empty one.
    pub fn pass(&mut self, now: Instant) -> rusqlite::Result<Pass> {
        // A catalog that cannot be read, or that has no `dialogue` table
        // yet, is an error and not an empty list, so the index keeps what
        // it holds.
        let rows = rows(&self.files.database)?;
        if self.files.torn.swap(false, Ordering::AcqRel) {
            index::remove(&self.files.dialogue.index);
        }
        match self.write(&rows, now) {
            Err(error) if index::torn(&error) => {
                index::remove(&self.files.dialogue.index);
                self.write(&rows, now)
            }
            ended => ended,
        }
    }

    // What the index's volume allows now. An index with no room at all is
    // deleted here.
    pub fn look(&mut self) -> Room {
        let room = self.volume.look((self.files.free)());
        if room == Room::Gone {
            index::remove(&self.files.dialogue.index);
        }
        room
    }

    fn write(&mut self, rows: &[Video], now: Instant) -> rusqlite::Result<Pass> {
        if self.look() == Room::Gone {
            record_dialogue_index(0, rows.len());
            return Ok(Pass::Pending);
        }
        let files = self.files.clone();
        let mut index = Index::open(&files.dialogue.index)?;
        let held = index.held()?;
        let named: HashSet<Key> = rows.iter().map(Video::key).collect();
        let gone: Vec<Key> = held
            .keys()
            .filter(|key| !named.contains(*key))
            .cloned()
            .collect();
        let filling = !gone.is_empty() && self.filling(rows.len(), held.len(), now);
        let mut videos = held.len();
        if gone.is_empty() {
            self.thin = None;
        }
        if !filling {
            videos -= gone.len();
            if videos == 0 {
                // To delete the file needs no space, and to empty it does.
                drop(index);
                index::remove(&files.dialogue.index);
                index = Index::open(&files.dialogue.index)?;
            } else {
                index.remove(&gone)?;
            }
        }

        let roots: HashMap<&str, &Path> = files
            .dialogue
            .roots
            .iter()
            .map(|(library, root)| (library.as_str(), root.as_path()))
            .collect();
        let mut pending = 0;
        let mut work: HashMap<String, (PathBuf, Vec<Job>)> = HashMap::new();
        for (place, row) in rows.iter().enumerate() {
            let known = held.get(&row.key());
            let Some(root) = roots.get(row.library.as_str()) else {
                continue;
            };
            if known.is_some_and(|(text, at)| *text == row.text && *at == row.modified) {
                continue;
            }
            pending += 1;
            let (_, jobs) = work
                .entry(row.library.clone())
                .or_insert_with(|| (root.to_path_buf(), Vec::new()));
            jobs.push(Job {
                place,
                text: row.text.clone(),
                known: known
                    .filter(|(text, _)| *text == row.text)
                    .map(|(_, at)| *at),
            });
        }
        record_dialogue_index(videos, pending);

        let mut room = self.volume.look((files.free)());
        if room == Room::Ample {
            let mut reading = self.roots.read(work);
            loop {
                let read = batch(&mut reading, rows);
                if self.shared.stopping() {
                    return Ok(Pass::Pending);
                }
                room = self.volume.look((files.free)());
                if read.is_empty() || room != Room::Ample {
                    break;
                }
                // The file that was read can be older than the one the row
                // names, because a network volume can answer with what it
                // held before. The index keeps the time of what it read, so
                // such a row stays pending.
                pending -= read.iter().filter(|text| text.current).count();
                videos += read
                    .iter()
                    .filter(|text| !held.contains_key(&text.video.key()))
                    .count();
                index.put(read.into_iter().map(|text| (text.video, text.lines)))?;
                record_dialogue_index(videos, pending);
            }
        }
        if room != Room::Gone {
            index.trim()?;
        }
        drop(index);
        // An index of nothing is no file at all.
        if room == Room::Gone || videos == 0 {
            index::remove(&files.dialogue.index);
            record_dialogue_index(0, pending);
        }
        Ok(match pending == 0 && !filling {
            true => Pass::Done,
            false => Pass::Pending,
        })
    }

    // Whether the catalog, which leaves out some videos of the index, may
    // be a copy that is still filling. It is one from the time it names less
    // than half of them until it names them all, or until it has had long
    // enough. An index that dropped the others would read every one of them
    // again minutes later.
    fn filling(&mut self, named: usize, held: usize, now: Instant) -> bool {
        if self.thin.is_none() && named * 2 >= held {
            return false;
        }
        let since = *self.thin.get_or_insert(now);
        let filling = now.saturating_duration_since(since) < FILLING;
        if !filling {
            self.thin = None;
        }
        filling
    }
}

// One text that was read, on its way into the index.
struct Fresh {
    video: Video,
    lines: Vec<Line>,
    // Whether it is the file the catalog's row names.
    current: bool,
}

// The texts of the next commit. A file that is missing, or that is the one
// the index already holds, is in none, and its row stays pending.
fn batch(reading: &mut Reading, rows: &[Video]) -> Vec<Fresh> {
    let (mut read, mut bytes) = (Vec::new(), 0);
    for told in reading {
        let Some(text) = told.text else {
            continue;
        };
        let row = &rows[told.place];
        bytes += text.bytes;
        read.push(Fresh {
            current: text.modified == row.modified,
            video: Video {
                modified: text.modified,
                ..row.clone()
            },
            lines: text.lines,
        });
        if read.len() >= BATCH || bytes >= BATCH_BYTES {
            break;
        }
    }
    read
}

// The catalog's rows: films first, the best rated of them first of all,
// which is the order they are indexed in and so the order a common line
// answers in.
fn rows(database: &Path) -> rusqlite::Result<Vec<Video>> {
    let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
    let connection = Connection::open_with_flags(database, flags)?;
    collect(
        &connection,
        "SELECT dialogue.library, dialogue.path, dialogue.language, dialogue.text, \
                dialogue.modified, \
                (SELECT MAX(IFNULL(movies.rating, 0)) FROM file_items \
                   JOIN movies ON movies.library = file_items.library \
                              AND movies.id = file_items.item \
                  WHERE file_items.library = dialogue.library \
                    AND file_items.path = dialogue.path) AS film \
         FROM dialogue ORDER BY film IS NULL, film DESC, dialogue.path, dialogue.language",
        &[],
        |row| {
            Ok(Video {
                library: row.get(0)?,
                path: row.get(1)?,
                language: row.get(2)?,
                text: row.get(3)?,
                modified: row.get(4)?,
                episode: row.get::<_, Option<f64>>(5)?.is_none(),
            })
        },
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::Change;
    use crate::catalog::local::clock::Manual;

    #[test]
    fn a_pass_follows_a_change_after_the_quiet() {
        let shared = Shared::default();
        shared.mark(Change::Catalog);
        let mut clock = Manual::new();
        assert_eq!(rest(&shared, 0, None, &mut clock), Some(1));
        assert_eq!(clock.elapsed(), QUIET);
    }

    #[test]
    fn a_pass_that_left_something_out_comes_again_with_no_change() {
        let shared = Shared::default();
        let mut clock = Manual::new();
        assert_eq!(rest(&shared, 0, Some(RETRY), &mut clock), Some(0));
        assert_eq!(clock.elapsed(), RETRY);
    }

    // A clock in a catalog that never rests: one change each second.
    struct Restless(Manual);

    impl Clock for Restless {
        fn now(&self) -> Instant {
            self.0.now()
        }

        fn wait<'a>(
            &mut self,
            shared: &'a Shared,
            mut revision: std::sync::MutexGuard<'a, u64>,
            _: Option<Duration>,
        ) -> std::sync::MutexGuard<'a, u64> {
            *revision += 1;
            self.0.wait(shared, revision, Some(Duration::from_secs(1)))
        }
    }

    #[test]
    fn a_pass_comes_though_the_changes_never_stop() {
        let mut clock = Restless(Manual::stopping_after(LONGEST * 2));
        assert!(rest(&Shared::default(), 0, None, &mut clock).is_some());
        assert_eq!(clock.0.elapsed(), LONGEST + Duration::from_secs(1));
    }

    #[test]
    fn a_commit_holds_few_large_texts() {
        let dir = tempfile::TempDir::new().unwrap();
        let row = |number: usize| Video {
            library: "features".into(),
            path: format!("{number}.mkv"),
            language: "en".into(),
            text: format!("{number}.srt"),
            modified: 0,
            episode: false,
        };
        let rows: Vec<Video> = (0..5).map(row).collect();
        for video in &rows {
            std::fs::write(dir.path().join(&video.text), vec![b'a'; BATCH_BYTES / 2]).unwrap();
        }
        let jobs = (0..rows.len())
            .map(|place| Job {
                place,
                text: rows[place].text.clone(),
                known: None,
            })
            .collect();
        let mut roots = Roots::new(roots::PATIENCE, Arc::default());
        let work = HashMap::from([("features".to_string(), (dir.path().to_path_buf(), jobs))]);
        let mut reading = roots.read(work);
        let sizes = [(); 4].map(|()| batch(&mut reading, &rows).len());
        assert_eq!(sizes, [2, 2, 1, 0]);
    }

    #[test]
    fn a_stopped_source_ends_the_rest() {
        let shared = Shared::default();
        let mut clock = Manual::stopping_after(QUIET);
        assert_eq!(rest(&shared, 0, None, &mut clock), None);
    }
}
