// The thread that keeps the index current. It compares the catalog's rows
// with what the index holds, reads the files that differ, and writes them
// in small commits, so a search reads the first films while the rest are
// still being read. A library volume can be slow or away, and only this
// thread waits for one.

use std::collections::{HashMap, HashSet};
use std::fs::File;
use std::io::Read;
use std::path::{Component, Path};
use std::sync::Arc;
use std::sync::atomic::Ordering;
use std::thread;
use std::time::{Duration, UNIX_EPOCH};

use rusqlite::{Connection, OpenFlags};

use super::Files;
use crate::catalog::dialogue::index::{self, Index, Key, Video};
use crate::catalog::dialogue::srt::{self, Line};
use crate::catalog::local::clock::Clock;
use crate::catalog::local::collect;
use crate::catalog::local::updates::Shared;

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

// How many videos one commit holds, which bounds the memory of a pass and
// what a stop loses.
const BATCH: usize = 32;

// How many videos a pass writes before the index is worth merging.
const MERGE: usize = 256;

// The most of one text file that is read. The longest films hold a few
// hundred KiB of text, so a larger file is not one.
const FILE_BYTES: u64 = 8 << 20;

/// How a pass ended.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Pass {
    /// The index holds every text the catalog names.
    Done,
    /// Some text could not be read, or there was no room for it.
    Pending,
}

pub(super) fn follow(files: Arc<Files>, shared: Arc<Shared>, mut clock: impl Clock) {
    thread::spawn(move || {
        // Reading and folding a library's text takes minutes of one core.
        // On Linux the priority is the calling thread's own, so the frame
        // keeps its share of a small machine.
        let _ = rustix::process::nice(19);
        let mut seen = 0;
        let mut retry = RETRY;
        loop {
            let ended = pass(&files, &shared).unwrap_or_else(|error| {
                eprintln!("media-browser: cannot index the dialogue: {error}");
                Pass::Pending
            });
            let after = match ended {
                Pass::Done => None,
                Pass::Pending => Some(retry),
            };
            let Some(revision) = rest(&shared, seen, after, &mut clock) else {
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

// One pass over the rows. An index that turns out to be damaged on the way
// is removed, and the pass runs again over an empty one.
pub(super) fn pass(files: &Files, shared: &Shared) -> rusqlite::Result<Pass> {
    // A catalog that cannot be read, or that has no `dialogue` table yet,
    // is an error and not an empty list, so the index keeps what it holds.
    let rows = rows(&files.database)?;
    if files.torn.swap(false, Ordering::AcqRel) {
        index::remove(&files.dialogue.index);
    }
    match write(files, shared, &rows) {
        Err(error) if index::torn(&error) => {
            index::remove(&files.dialogue.index);
            write(files, shared, &rows)
        }
        ended => ended,
    }
}

fn write(files: &Files, shared: &Shared, rows: &[Video]) -> rusqlite::Result<Pass> {
    if !roomy(files) {
        return Ok(Pass::Pending);
    }
    let mut index = Index::open(&files.dialogue.index)?;
    let held = index.held()?;
    let named: HashSet<Key> = rows.iter().map(Video::key).collect();
    let gone: Vec<Key> = held
        .keys()
        .filter(|key| !named.contains(*key))
        .cloned()
        .collect();
    index.remove(&gone)?;

    let roots: HashMap<&str, &Path> = files
        .dialogue
        .roots
        .iter()
        .map(|(library, root)| (library.as_str(), root.as_path()))
        .collect();
    let mut written = gone.len();
    let stale: Vec<&Video> = rows
        .iter()
        .filter(|row| roots.contains_key(row.library.as_str()))
        .filter(|row| held.get(&row.key()) != Some(&(row.text.clone(), row.modified)))
        .collect();
    let mut pending = stale.len();
    for batch in stale.chunks(BATCH) {
        if shared.stopping() {
            return Ok(Pass::Pending);
        }
        if !roomy(files) {
            break;
        }
        let mut read = Vec::new();
        for row in batch {
            let known = held
                .get(&row.key())
                .filter(|(text, _)| *text == row.text)
                .map(|(_, modified)| *modified);
            // A file that is missing, or that is the one the index already
            // holds, leaves its row pending.
            if let Some(Text::Read(modified, lines)) =
                text(roots[row.library.as_str()], &row.text, known)
            {
                // The file that was read can be older than the one the
                // row names, because a network volume can answer with
                // what it held before. The index keeps the time of what
                // it read, so such a row stays pending.
                pending -= usize::from(modified == row.modified);
                let video = Video {
                    modified,
                    ..(*row).clone()
                };
                read.push((video, lines));
            }
        }
        index.put(&read)?;
        written += read.len();
    }
    if written >= MERGE {
        index.settle()?;
    }
    crate::metrics::record_dialogue_index(index.held()?.len(), pending);
    Ok(match pending {
        0 => Pass::Done,
        _ => Pass::Pending,
    })
}

// Whether the index's volume has more than the reserve free. The answer is
// kept for the search and logged when it changes, because a search that
// finds titles only looks the same whether nothing says the line or
// nothing could be indexed.
fn roomy(files: &Files) -> bool {
    let dialogue = &files.dialogue;
    let directory = dialogue.index.parent().unwrap_or(Path::new("/"));
    let free = rustix::fs::statvfs(directory)
        .map(|volume| volume.f_bavail.saturating_mul(volume.f_frsize));
    // A volume that does not say is written to, and a write that fails is
    // an error of its own.
    let short = free.is_ok_and(|free| free < dialogue.reserve);
    if short != files.short.swap(short, Ordering::AcqRel) {
        eprintln!(
            "media-browser: the volume of the dialogue index has {} the {} MiB it must keep \
             free, so a search reads {}",
            if short { "less than" } else { "again" },
            dialogue.reserve >> 20,
            if short { "titles only" } else { "dialogue too" },
        );
    }
    crate::metrics::record_dialogue_short(short);
    !short
}

enum Text {
    // The file's own modified time, and its lines.
    Read(i64, Vec<Line>),
    // The file is the one the index already holds.
    Known,
}

// One text file. Nothing where it cannot be read, or where its path would
// leave the library's root.
fn text(root: &Path, relative: &str, known: Option<i64>) -> Option<Text> {
    let relative = Path::new(relative);
    let inside = relative
        .components()
        .all(|part| matches!(part, Component::Normal(_)));
    if !inside {
        return None;
    }
    let file = File::open(root.join(relative)).ok()?;
    let modified = file.metadata().ok()?.modified().ok()?;
    let modified = modified.duration_since(UNIX_EPOCH).ok()?.as_secs() as i64;
    if known == Some(modified) {
        return Some(Text::Known);
    }
    let mut bytes = Vec::new();
    file.take(FILE_BYTES).read_to_end(&mut bytes).ok()?;
    Some(Text::Read(modified, srt::lines(&bytes)))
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

    #[test]
    fn a_stopped_source_ends_the_rest() {
        let shared = Shared::default();
        let mut clock = Manual::stopping_after(QUIET);
        assert_eq!(rest(&shared, 0, None, &mut clock), None);
    }

    #[test]
    fn a_path_that_leaves_the_root_is_not_read() {
        let dir = tempfile::TempDir::new().unwrap();
        std::fs::create_dir(dir.path().join("root")).unwrap();
        std::fs::write(dir.path().join("a.srt"), "").unwrap();
        let root = dir.path().join("root");
        let outside = dir.path().join("a.srt");
        assert!(text(&root, "../a.srt", None).is_none());
        assert!(text(&root, outside.to_str().unwrap(), None).is_none());
    }
}
