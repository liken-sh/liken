// The changes of a store that is a Database of sqlite-operator. Its agent says
// on one socket that the file has a new change, and the file says which tables
// and rows have it. So one thread serves every table, where a Corrosion agent
// has a stream for each. This file has the thread and the catalog, and
// `progress.rs` has the progress store.

use std::io::{BufRead, BufReader, ErrorKind};
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::sync::{Arc, OnceLock};
use std::thread;

use rusqlite::{Connection, OpenFlags, Transaction};

use super::{BACKOFF_CEILING, BACKOFF_FLOOR, READ_TIMEOUT, Shared, indexed, pause};
use crate::catalog::Change;
use crate::catalog::local::clock::Clock;

const PAGE_TABLES: [&str; 4] = ["movies", "series", "episodes", "themes"];

/// The thread, as the source holds it. It ends when the source halts.
pub(in crate::catalog::local) struct Feed {
    dialogue: Arc<OnceLock<Arc<Shared>>>,
}

impl Feed {
    /// Mark these when a row of the `dialogue` table changes.
    pub fn mark_dialogue(&self, changes: Arc<Shared>) {
        let _ = self.dialogue.set(changes);
    }
}

/// Start the thread. It reads the state of the file before it returns, so a
/// change after the first read of the source marks a new one.
pub(in crate::catalog::local) fn follow(
    shared: Arc<Shared>,
    database: PathBuf,
    socket: PathBuf,
    clock: impl Clock,
) -> Feed {
    let dialogue = Arc::new(OnceLock::new());
    let mut file = File::new(database);
    let _ = file.changes();
    let marks = dialogue.clone();
    let changed = shared.clone();
    run(shared, socket, clock, move || {
        mark(&file.changes(), &changed, &marks);
    });
    Feed { dialogue }
}

// Call `changed` each time the agent says that the file changed, until the
// source halts.
fn run(
    shared: Arc<Shared>,
    socket: PathBuf,
    mut clock: impl Clock,
    mut changed: impl FnMut() + Send + 'static,
) {
    thread::spawn(move || {
        let mut backoff = BACKOFF_FLOOR;
        while !shared.stopping() {
            if listen(&socket, &shared, &mut changed) {
                backoff = BACKOFF_FLOOR;
            }
            pause(&shared, backoff, &mut clock);
            backoff = (backoff * 2).min(BACKOFF_CEILING);
        }
    });
}

// Read one connection to its end, and answer whether the agent said anything.
// The agent says `changed` first on each connection, so a change from the time
// between two connections is not lost, and the end of one marks nothing.
fn listen(socket: &Path, shared: &Shared, changed: &mut impl FnMut()) -> bool {
    let Ok(stream) = UnixStream::connect(socket) else {
        return false;
    };
    if stream.set_read_timeout(Some(READ_TIMEOUT)).is_err() {
        return false;
    }
    let mut reader = BufReader::new(stream);
    let mut line = String::new();
    let mut heard = false;
    while !shared.stopping() {
        match reader.read_line(&mut line) {
            Ok(0) => break,
            Ok(_) => {
                if says_changed(&line) {
                    heard = true;
                    changed();
                }
                line.clear();
            }
            Err(error) if matches!(error.kind(), ErrorKind::WouldBlock | ErrorKind::TimedOut) => {}
            Err(_) => break,
        }
    }
    heard
}

fn says_changed(line: &str) -> bool {
    serde_json::from_str::<serde_json::Value>(line).is_ok_and(|said| said.get("changed").is_some())
}

fn mark(changes: &Changes, shared: &Shared, dialogue: &OnceLock<Arc<Shared>>) {
    // One mark for all tables, because each one makes the browser read its page
    // again.
    if !changes.pages.is_empty() {
        shared.raise(
            Change::Catalog,
            changes.pages.iter().any(|table| indexed(table)),
        );
    }
    if changes.dialogue
        && let Some(dialogue) = dialogue.get()
    {
        dialogue.mark(Change::Catalog);
    }
}

// What changed in the file.
#[derive(Debug, PartialEq, Eq)]
struct Changes {
    pages: Vec<&'static str>,
    dialogue: bool,
}

// The copy that a file is, and the number of its newest change. Another `site`
// is another copy, whose numbers say nothing about this one.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct State {
    site: i64,
    seq: i64,
}

struct File {
    database: PathBuf,
    connection: Option<Connection>,
    seen: Option<State>,
}

impl File {
    fn new(database: PathBuf) -> Self {
        Self {
            database,
            connection: None,
            seen: None,
        }
    }

    // Read what is new since the last call. `news` gets the number after which a
    // change is new, and nothing when any row can be new: at the first call, in
    // another copy, and after an error.
    fn read<T>(
        &mut self,
        news: impl FnOnce(&Transaction, Option<i64>) -> rusqlite::Result<T>,
    ) -> rusqlite::Result<T> {
        let seen = self.seen.take();
        let connection = match self.connection.take() {
            Some(connection) => connection,
            None => Connection::open_with_flags(
                &self.database,
                OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
            )?,
        };
        // One transaction, so the state and the tables are of one moment.
        let snapshot = connection.unchecked_transaction()?;
        let now = snapshot.query_row("SELECT site, seq FROM liken_state", [], |row| {
            Ok(State {
                site: row.get(0)?,
                seq: row.get(1)?,
            })
        })?;
        let after = seen.filter(|seen| seen.site == now.site);
        let found = news(&snapshot, after.map(|seen| seen.seq))?;
        drop(snapshot);
        self.seen = Some(now);
        self.connection = Some(connection);
        Ok(found)
    }

    // The tables of the catalog with a change since the last call. A file that
    // cannot be read can have a change in each, so the browser reads it again
    // and logs why it cannot.
    fn changes(&mut self) -> Changes {
        self.read(|snapshot, after| {
            let mut changes = Changes {
                pages: Vec::new(),
                dialogue: changed(snapshot, "dialogue", after)?,
            };
            for table in PAGE_TABLES {
                if changed(snapshot, table, after)? {
                    changes.pages.push(table);
                }
            }
            Ok(changes)
        })
        .unwrap_or_else(|_| Changes {
            pages: PAGE_TABLES.to_vec(),
            dialogue: true,
        })
    }
}

fn changed(snapshot: &Transaction, table: &str, after: Option<i64>) -> rusqlite::Result<bool> {
    let Some(after) = after else {
        return Ok(true);
    };
    snapshot
        .prepare_cached(&format!(
            "SELECT EXISTS (SELECT 1 FROM liken_sync_{table} WHERE liken_seq > ?1)"
        ))?
        .query_row([after], |row| row.get(0))
}

pub(in crate::catalog::local) mod progress;

#[cfg(test)]
mod tests;
