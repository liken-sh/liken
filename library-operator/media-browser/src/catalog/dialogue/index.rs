// The dialogue index: a SQLite file this screen owns, with one full-text
// row for each video's words and the lines themselves beside it, so a
// quote needs no read of the library's volume. The text is a copy of files
// the volume holds, so the file is a cache: one that is missing, torn, or
// from another version of the browser is built again from nothing.

use std::collections::HashMap;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard};
use std::time::Duration;

use flate2::Compression;
use flate2::read::ZlibDecoder;
use flate2::write::ZlibEncoder;
use rusqlite::{Connection, ErrorCode, InterruptHandle, OpenFlags, OptionalExtension, params};

use super::spoken;
use super::srt::Line;

// What the file holds and how its words fold. A change to the tables, to
// `spoken`, or to the search fold raises it, because an index folded one
// way answers nothing to a query folded another.
const VERSION: i64 = 2;

// contentless: the words table keeps no copy of the text, and
// contentless_delete lets a row go without it. The tokenizer only splits,
// because every word reaches it folded.
const SCHEMA: &str = "
CREATE TABLE videos (
    id INTEGER PRIMARY KEY,
    library TEXT NOT NULL,
    path TEXT NOT NULL,
    language TEXT NOT NULL,
    text TEXT NOT NULL,
    modified INTEGER NOT NULL,
    UNIQUE (library, path, language)
);
CREATE TABLE lines (id INTEGER PRIMARY KEY, lines BLOB NOT NULL);
CREATE VIRTUAL TABLE words USING fts5(
    text, content='', contentless_delete=1, tokenize='ascii'
);
";

// The pages each connection keeps, in KiB. The memory of a screen is
// bounded by the smallest machine that drives one, and a phrase reads less
// than this.
const CACHE_KIB: i64 = 8_192;

// How large the write-ahead log may stay after a build.
const LOG_BYTES: i64 = 8 << 20;

// How many videos one commit takes out, and how many free pages one step
// gives back. A step goes through the log before the file shrinks, so its
// size is the space that a removal needs first: 4 MiB of pages.
const REMOVED: usize = 128;
const PAGES: i64 = 1_024;

// How long one connection waits for the other's write.
const BUSY: Duration = Duration::from_secs(5);

// The first id of an episode. A read answers in the order of the ids and
// stops at its limit, so a line that hundreds of videos hold answers with
// films first.
const EPISODES: i64 = 1 << 40;

/// One row of the catalog's `dialogue` table: a video, and the file that
/// holds its text.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Video {
    pub library: String,
    pub path: String,
    pub language: String,
    pub text: String,
    pub modified: i64,
    /// Whether the video is an episode's and not a film's.
    pub episode: bool,
}

/// What names a video in the index: the library, the path, and the
/// language of the text.
pub type Key = (String, String, String);

impl Video {
    pub fn key(&self) -> Key {
        (
            self.library.clone(),
            self.path.clone(),
            self.language.clone(),
        )
    }
}

/// The index as the thread that keeps it current writes it.
pub struct Index {
    connection: Connection,
}

impl Index {
    /// Open the file, and build an empty one in place of a file this
    /// version cannot read.
    pub fn open(path: &Path) -> rusqlite::Result<Self> {
        match Self::current(path) {
            Ok(Some(index)) => return Ok(index),
            Ok(None) => {}
            Err(error) if torn(&error) => {}
            Err(error) => return Err(error),
        }
        remove(path);
        let connection = Self::connect(path)?;
        connection.execute_batch(SCHEMA)?;
        connection.pragma_update(None, "user_version", VERSION)?;
        Ok(Self { connection })
    }

    fn current(path: &Path) -> rusqlite::Result<Option<Self>> {
        if !path.exists() {
            return Ok(None);
        }
        let connection = Self::connect(path)?;
        let version: i64 = connection.query_row("PRAGMA user_version", (), |row| row.get(0))?;
        if version != VERSION {
            return Ok(None);
        }
        connection.query_row("SELECT COUNT(*) FROM videos", (), |_| Ok(()))?;
        Ok(Some(Self { connection }))
    }

    // A write-ahead log lets the search read while a build writes. A crash
    // can then lose the last commits, and the next start indexes those
    // videos again.
    fn connect(path: &Path) -> rusqlite::Result<Connection> {
        let connection = Connection::open(path)?;
        connection.busy_timeout(BUSY)?;
        // Free pages can leave the end of the file. SQLite takes this only
        // before the file holds anything, the log's mark included.
        connection.pragma_update(None, "auto_vacuum", "incremental")?;
        connection.pragma_update(None, "journal_mode", "wal")?;
        connection.pragma_update(None, "synchronous", "normal")?;
        connection.pragma_update(None, "journal_size_limit", LOG_BYTES)?;
        connection.pragma_update(None, "cache_size", -CACHE_KIB)?;
        Ok(connection)
    }

    /// The text and the modified time each video was indexed from.
    pub fn held(&self) -> rusqlite::Result<HashMap<Key, (String, i64)>> {
        let mut statement = self
            .connection
            .prepare("SELECT library, path, language, text, modified FROM videos")?;
        let rows = statement.query_map((), |row| {
            Ok((
                (row.get(0)?, row.get(1)?, row.get(2)?),
                (row.get(3)?, row.get(4)?),
            ))
        })?;
        rows.collect()
    }

    /// Index these videos, each with the lines of its text, in one commit.
    /// A search sees the whole commit or none of it.
    pub fn put(
        &mut self,
        videos: impl IntoIterator<Item = (Video, Vec<Line>)>,
    ) -> rusqlite::Result<()> {
        let commit = self
            .connection
            .transaction_with_behavior(rusqlite::TransactionBehavior::Immediate)?;
        for (video, lines) in videos {
            drop_video(&commit, &video.key())?;
            let (floor, ceiling) = match video.episode {
                true => (EPISODES, i64::MAX),
                false => (1, EPISODES),
            };
            let id: i64 = commit.query_row(
                "SELECT IFNULL(MAX(id) + 1, ?1) FROM videos WHERE id >= ?1 AND id < ?2",
                (floor, ceiling),
                |row| row.get(0),
            )?;
            let said: Vec<Line> = lines
                .iter()
                .map(|line| Line {
                    start_ms: line.start_ms,
                    text: spoken::spoken(&line.text).replace('\n', " "),
                })
                .filter(|line| !line.text.is_empty())
                .collect();
            let words: Vec<String> = said
                .iter()
                .flat_map(|line| spoken::words(&line.text))
                .collect();
            commit
                .prepare_cached(
                    "INSERT INTO videos (id, library, path, language, text, modified) \
                     VALUES (?, ?, ?, ?, ?, ?)",
                )?
                .execute(params![
                    id,
                    video.library,
                    video.path,
                    video.language,
                    video.text,
                    video.modified
                ])?;
            commit
                .prepare_cached("INSERT INTO lines (id, lines) VALUES (?, ?)")?
                .execute(params![id, packed(&said)])?;
            commit
                .prepare_cached("INSERT INTO words (rowid, text) VALUES (?, ?)")?
                .execute(params![id, words.join(" ")])?;
        }
        commit.commit()
    }

    /// Take these videos out, and give their space back on the way, so a
    /// large removal needs no more free space than a small one.
    pub fn remove(&mut self, videos: &[Key]) -> rusqlite::Result<()> {
        for some in videos.chunks(REMOVED) {
            let commit = self
                .connection
                .transaction_with_behavior(rusqlite::TransactionBehavior::Immediate)?;
            for video in some {
                drop_video(&commit, video)?;
            }
            commit.commit()?;
            self.trim()?;
        }
        match videos.is_empty() {
            true => Ok(()),
            false => self.merge(),
        }
    }

    // Take the words of the videos that left out of the file. FTS5 only
    // marks them as gone, and drops them when it merges the pieces they are
    // in, which it does on its own only as new words come. Each step writes
    // a bounded number of pages, and one that had nothing to merge changes
    // no row but its own.
    fn merge(&self) -> rusqlite::Result<()> {
        loop {
            let before = self.connection.total_changes();
            self.connection.execute(
                "INSERT INTO words (words, rank) VALUES ('merge', ?)",
                [PAGES / 2],
            )?;
            let changed = self.connection.total_changes() - before;
            self.trim()?;
            if changed < 2 {
                return Ok(());
            }
        }
    }

    /// Give the free pages of the file and the space of its log back to the
    /// volume. The words are not merged into one piece here. FTS5 merges
    /// them as they are written, and a phrase reads as fast that way, while
    /// a full merge writes the whole index a second time first.
    pub fn trim(&self) -> rusqlite::Result<()> {
        loop {
            self.connection
                .query_row("PRAGMA wal_checkpoint(TRUNCATE)", (), |_| Ok(()))?;
            let free = self.free()?;
            if free == 0 {
                return Ok(());
            }
            let mut step = self
                .connection
                .prepare_cached(&format!("PRAGMA incremental_vacuum({PAGES})"))?;
            let mut pages = step.query(())?;
            while pages.next()?.is_some() {}
            if self.free()? >= free {
                return Ok(());
            }
        }
    }

    fn free(&self) -> rusqlite::Result<i64> {
        self.connection
            .query_row("PRAGMA freelist_count", (), |row| row.get(0))
    }
}

fn drop_video(connection: &Connection, video: &Key) -> rusqlite::Result<()> {
    let id: Option<i64> = connection
        .prepare_cached("SELECT id FROM videos WHERE library = ? AND path = ? AND language = ?")?
        .query_row(params![video.0, video.1, video.2], |row| row.get(0))
        .optional()?;
    let Some(id) = id else {
        return Ok(());
    };
    for sql in [
        "DELETE FROM words WHERE rowid = ?",
        "DELETE FROM lines WHERE id = ?",
        "DELETE FROM videos WHERE id = ?",
    ] {
        connection.prepare_cached(sql)?.execute([id])?;
    }
    Ok(())
}

/// Whether an error says the file is no index at all, or a damaged one.
pub fn torn(error: &rusqlite::Error) -> bool {
    matches!(
        error.sqlite_error_code(),
        Some(ErrorCode::DatabaseCorrupt | ErrorCode::NotADatabase)
    ) || matches!(
        error,
        rusqlite::Error::SqliteFailure(_, Some(message)) if message.contains("no such table")
    ) || matches!(
        error,
        rusqlite::Error::SqlInputError { msg, .. } if msg.contains("no such table")
    )
}

// Held while a reader opens the index and while the index is deleted. SQLite
// opens the file, its log, and its shared memory one after another, each by
// its path. A reader that opened the old file and then the shared memory of
// a new one would find no lock on it, because the locks of one process never
// stand in its own way, and would cut it short under the writer that has it
// mapped, which ends the process. The lock is the process's own and not one
// index's, as those locks are.
static OPENING: Mutex<()> = Mutex::new(());

fn opening() -> MutexGuard<'static, ()> {
    OPENING.lock().unwrap_or_else(|held| held.into_inner())
}

/// Remove the index and the two files SQLite keeps beside it. A search that
/// has it open reads on in the old file.
pub fn remove(path: &Path) {
    let _opening = opening();
    for tail in ["", "-wal", "-shm"] {
        let mut name = path.as_os_str().to_owned();
        name.push(tail);
        let _ = std::fs::remove_file(PathBuf::from(name));
    }
}

/// The index as a search reads it, on a connection of its own.
pub struct Reader {
    connection: Connection,
}

impl Reader {
    /// Open the file to read. One that is not there, or that another
    /// version wrote, is an error, and the writer builds a new one.
    pub fn open(path: &Path) -> rusqlite::Result<Self> {
        // The version is the first read, and the first read opens the log
        // and the shared memory. All three files are of one index once this
        // lock is gone, and nothing opens them by their paths again.
        let _opening = opening();
        let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
        let connection = Connection::open_with_flags(path, flags)?;
        connection.busy_timeout(BUSY)?;
        connection.pragma_update(None, "cache_size", -CACHE_KIB)?;
        let version: i64 = connection.query_row("PRAGMA user_version", (), |row| row.get(0))?;
        match version == VERSION {
            true => Ok(Self { connection }),
            false => Err(rusqlite::Error::QueryReturnedNoRows),
        }
    }

    /// What ends a read from another thread.
    pub fn interrupt(&self) -> InterruptHandle {
        self.connection.get_interrupt_handle()
    }

    /// The ids of the videos one full-text expression meets, films first,
    /// up to this many.
    pub fn matching(&self, expression: &str, limit: usize) -> rusqlite::Result<Vec<i64>> {
        let mut statement = self
            .connection
            .prepare_cached("SELECT rowid FROM words WHERE words MATCH ? LIMIT ?")?;
        let rows = statement.query_map(params![expression, limit as i64], |row| row.get(0))?;
        rows.collect()
    }

    /// The library and the path of one video, and the language of its text.
    pub fn video(&self, id: i64) -> rusqlite::Result<(String, String, String)> {
        self.connection
            .prepare_cached("SELECT library, path, language FROM videos WHERE id = ?")?
            .query_row([id], |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?)))
    }

    /// The lines of one video.
    pub fn lines(&self, id: i64) -> rusqlite::Result<Vec<Line>> {
        let packed: Vec<u8> = self
            .connection
            .prepare_cached("SELECT lines FROM lines WHERE id = ?")?
            .query_row([id], |row| row.get(0))?;
        Ok(unpacked(&packed))
    }
}

// The lines as one compressed text: the start and the words of each, a tab
// between them. A line holds no break of its own by then.
fn packed(lines: &[Line]) -> Vec<u8> {
    let mut text = String::new();
    for line in lines {
        text.push_str(&format!("{}\t{}\n", line.start_ms, line.text));
    }
    let mut encoder = ZlibEncoder::new(Vec::new(), Compression::new(6));
    let written = encoder.write_all(text.as_bytes());
    // A write into memory does not fail.
    written.and_then(|()| encoder.finish()).unwrap_or_default()
}

fn unpacked(packed: &[u8]) -> Vec<Line> {
    let mut text = String::new();
    if ZlibDecoder::new(packed).read_to_string(&mut text).is_err() {
        return Vec::new();
    }
    text.lines()
        .filter_map(|row| {
            let (start, text) = row.split_once('\t')?;
            Some(Line {
                start_ms: start.parse().ok()?,
                text: text.to_string(),
            })
        })
        .collect()
}

#[cfg(test)]
mod tests;
