//! The changes of a copy, by table.

use rusqlite::Connection;

use crate::agent::Follow;
use crate::edits::Cursor;
use crate::error::Error;
use crate::stop::Until;
use crate::store::Store;

/// What [`Changes::next`] found.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct News {
    /// Whether this is the first answer, which also comes without a change. The
    /// program hears of every later change from now on.
    pub first: bool,
    /// The tables that changed since the last answer. Read them again.
    pub tables: Vec<String>,
    /// The state of the copy that this answer is about.
    pub cursor: Cursor,
}

/// One connection that follows the tables of a copy. From [`Store::changes`].
/// One of them can follow every table that a program reads.
#[derive(Debug)]
pub struct Changes {
    store: Store,
    follow: Follow,
    tables: Vec<String>,
    since: Cursor,
    first: bool,
    // The agent announced a change, and no read of the copy worked since then.
    unread: bool,
}

impl Changes {
    pub(crate) fn new(store: Store, follow: Follow, tables: &[&str], since: Cursor) -> Self {
        Self {
            store,
            follow,
            tables: tables.iter().map(|table| (*table).to_owned()).collect(),
            since,
            first: true,
            unread: false,
        }
    }

    /// Returns once one of the tables has an edit that no earlier answer was
    /// about. The first call returns as soon as the agent answers. Several
    /// changes can be one answer.
    ///
    /// After an error, the next call says what this one could not. When it was
    /// the read of the copy that failed, the next call reads at once and does not
    /// wait for another change.
    pub fn next(&mut self, until: &Until) -> Result<News, Error> {
        loop {
            if !self.unread {
                self.follow
                    .next(until)
                    .map_err(|error| self.store.during("following", error))?;
                self.unread = true;
            }
            let (tables, cursor) = self.store.read(|connection| {
                let now = Cursor::of(connection)?;
                changed(connection, &self.tables, self.since, now)
            })?;
            self.unread = false;
            let moved = cursor != self.since;
            self.since = cursor;
            let first = std::mem::take(&mut self.first);
            if first || !tables.is_empty() || (self.tables.is_empty() && moved) {
                return Ok(News {
                    first,
                    tables,
                    cursor,
                });
            }
        }
    }
}

// The tables with an edit past the cursor. A copy that became another one
// counts from another number, so every edit in it is past the cursor.
fn changed(
    connection: &Connection,
    tables: &[String],
    since: Cursor,
    now: Cursor,
) -> Result<Vec<String>, Error> {
    let past = if now.site == since.site { since.seq } else { 0 };
    let mut found = Vec::new();
    for table in tables {
        // sqlite-operator keeps the edits of a table in this one. The names of
        // tables are constants of the program.
        let query =
            format!("SELECT EXISTS (SELECT 1 FROM liken_sync_{table} WHERE liken_seq > ?1)");
        if connection
            .prepare_cached(&query)?
            .query_row([past], |row| row.get(0))?
        {
            found.push(table.clone());
        }
    }
    Ok(found)
}
