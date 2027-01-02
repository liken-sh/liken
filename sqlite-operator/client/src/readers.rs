//! The connections on which a program reads a file.

use std::path::{Path, PathBuf};
use std::sync::{Condvar, Mutex, MutexGuard, PoisonError};

use rusqlite::Connection;

use crate::connection;
use crate::error::Error;

// The page cache of one connection in KiB, as SQLite takes it.
const CACHE: &str = "-2000";

/// At most `most` connections. Each keeps a cache and its own form of the
/// schema, which is a few MiB, so a program has few of them.
#[derive(Debug)]
pub(crate) struct Readers {
    path: PathBuf,
    attach: Option<PathBuf>,
    most: usize,
    pool: Mutex<Pool>,
    returned: Condvar,
}

#[derive(Debug, Default)]
struct Pool {
    idle: Vec<Connection>,
    open: usize,
}

// One of the places of the pool. Without a connection in it, the place is free
// again, and the next read opens a new connection.
struct Taken<'a> {
    readers: &'a Readers,
    keep: Option<Connection>,
}

impl Readers {
    pub(crate) fn new(path: PathBuf, attach: Option<PathBuf>, most: usize) -> Self {
        Self {
            path,
            attach,
            most: most.max(1),
            pool: Mutex::default(),
            returned: Condvar::new(),
        }
    }

    /// Runs the work in one transaction that sees one state of the file.
    pub(crate) fn read<T>(
        &self,
        work: impl FnOnce(&Connection) -> Result<T, Error>,
    ) -> Result<T, Error> {
        let (mut taken, idle) = self.take();
        let connection = match idle {
            Some(connection) => connection,
            None => self.connect()?,
        };
        let transaction = connection.unchecked_transaction()?;
        let found = work(&transaction)?;
        transaction.finish()?;
        taken.keep = Some(connection);
        Ok(found)
    }

    fn take(&self) -> (Taken<'_>, Option<Connection>) {
        let full = |pool: &mut Pool| pool.idle.is_empty() && pool.open == self.most;
        let mut pool = self
            .returned
            .wait_while(self.pool(), full)
            .unwrap_or_else(PoisonError::into_inner);
        let idle = pool.idle.pop();
        pool.open += usize::from(idle.is_none());
        (
            Taken {
                readers: self,
                keep: None,
            },
            idle,
        )
    }

    fn pool(&self) -> MutexGuard<'_, Pool> {
        self.pool.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn connect(&self) -> Result<Connection, Error> {
        let connection =
            connection::open(&self.path, &[("cache_size", CACHE), ("query_only", "ON")])?;
        if let Some(attach) = &self.attach {
            attach_file(&connection, attach)?;
        }
        Ok(connection)
    }
}

// An attached file opens with the flags of the connection, so SQLite does not
// make this one either.
fn attach_file(connection: &Connection, path: &Path) -> rusqlite::Result<()> {
    connection.execute("ATTACH ?1 AS attached", [path.to_string_lossy()])?;
    Ok(())
}

impl Drop for Taken<'_> {
    fn drop(&mut self) {
        let mut pool = self.readers.pool();
        match self.keep.take() {
            Some(connection) => pool.idle.push(connection),
            None => pool.open -= 1,
        }
        drop(pool);
        self.readers.returned.notify_one();
    }
}
