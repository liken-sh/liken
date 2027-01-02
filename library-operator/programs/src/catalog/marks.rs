//! The marks of a walk: the name of every row that the volume holds, with the time of the walk that
//! found it. They are in a SQLite file that only the containers of one pod use, because every table
//! of a `Database` goes to every node.

use std::fs::{File, OpenOptions};
use std::io::ErrorKind;
use std::path::Path;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use rustix::fs::{FlockOperation, flock};
use sqlite_client::rusqlite::params;
use sqlite_client::{Error, Writer};

/// How far ahead of now a mark can be and still count. A rescan can make one while
/// [`Marks::begin`] runs.
const AHEAD: Duration = Duration::from_secs(5 * 60);

const BATCH: usize = 500;

/// A time as a mark has it, in nanoseconds since 1970.
pub fn time_of(now: SystemTime) -> i64 {
    now.duration_since(UNIX_EPOCH).map_or(0, |since| {
        i64::try_from(since.as_nanos()).unwrap_or(i64::MAX)
    })
}

pub struct Marks {
    writer: Writer,
}

impl Marks {
    /// Opens the file, and makes it if there is none. The containers of a pod do that at the same
    /// time, and SQLite fails at once when two of them give a new file its log, so a lock lets in
    /// one after the other.
    pub fn open(path: &Path) -> Result<Self, String> {
        Self::try_open(path)
            .map_err(|error| format!("could not open the file of the walk's marks: {error}"))
    }

    fn try_open(path: &Path) -> Result<Self, Box<dyn std::error::Error>> {
        let lock = OpenOptions::new()
            .create(true)
            .truncate(false)
            .write(true)
            .open(path.with_added_extension("lock"))?;
        flock(&lock, FlockOperation::LockExclusive)?;
        match File::create_new(path) {
            Err(error) if error.kind() != ErrorKind::AlreadyExists => return Err(error.into()),
            _ => {}
        }
        // Nobody needs the marks after a crash of the node, so no write waits for the disk.
        let writer = Writer::open(path, &[("journal_mode", "WAL"), ("synchronous", "OFF")])?;
        writer.write(|connection| {
            connection.execute_batch(
                "CREATE TABLE IF NOT EXISTS seen (id TEXT NOT NULL PRIMARY KEY, epoch INTEGER NOT NULL DEFAULT 0);
                 CREATE TABLE IF NOT EXISTS copy_of_the_job (one INTEGER PRIMARY KEY, site INTEGER NOT NULL) STRICT;",
            )?;
            Ok(())
        })?;
        Ok(Self { writer })
    }

    /// Starts a full walk at this time, in nanoseconds. It drops the marks from the future, which a
    /// node with a wrong clock left: they would keep a title that left the volume. A rescan drops
    /// none, because a walk can be running that began on such a clock.
    pub fn begin(&self, now: i64) -> Result<(), String> {
        let ahead = now.saturating_add(i64::try_from(AHEAD.as_nanos()).unwrap_or(i64::MAX));
        self.write(|connection| {
            Ok(connection.execute("DELETE FROM seen WHERE epoch > ?1", [ahead])?)
        })
    }

    /// Marks these names with a time. A name keeps the later one of its two times.
    pub fn mark(&self, names: &[String], epoch: i64) -> Result<(), String> {
        names.chunks(BATCH).try_for_each(|names| {
            self.write(|connection| {
                let mut mark = connection.prepare_cached(
                    "INSERT INTO seen (id, epoch) VALUES (?1, ?2) \
                     ON CONFLICT (id) DO UPDATE SET epoch = max(epoch, excluded.epoch)",
                )?;
                for name in names {
                    mark.execute(params![name, epoch])?;
                }
                Ok(0)
            })
        })
    }

    /// Drops the marks from before this time. What the walk kept has a later one.
    pub fn end(&self, epoch: i64) -> Result<(), String> {
        self.write(|connection| {
            Ok(connection.execute("DELETE FROM seen WHERE epoch < ?1", [epoch])?)
        })
    }

    /// The copy of the catalog in which the first container of this Job began.
    pub fn copy_of_the_job(&self, site: i64) -> Result<i64, String> {
        let began = self.writer.write(|connection| {
            connection.execute(
                "INSERT INTO copy_of_the_job (one, site) VALUES (1, ?1) ON CONFLICT (one) DO NOTHING",
                [site],
            )?;
            Ok(connection.query_row("SELECT site FROM copy_of_the_job", [], |row| row.get(0))?)
        });
        began.map_err(said)
    }

    fn write(
        &self,
        work: impl FnOnce(&sqlite_client::rusqlite::Connection) -> Result<usize, Error>,
    ) -> Result<(), String> {
        self.writer.write(work).map(|_| ()).map_err(said)
    }
}

fn said(error: Error) -> String {
    format!("could not write the walk's marks: {error}")
}
