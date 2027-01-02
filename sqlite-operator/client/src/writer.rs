//! The one connection on which a program writes a file.

use std::path::{Path, PathBuf};
use std::sync::{Mutex, PoisonError};

use rusqlite::{Connection, TransactionBehavior};

use crate::connection;
use crate::error::Error;

/// Writes one SQLite file, one transaction at a time. A [`Store`](crate::Store)
/// has one for its copy. A program that keeps a file of its own beside the
/// store, such as the marks of a walk, opens another one.
#[derive(Debug)]
pub struct Writer {
    path: PathBuf,
    pragmas: Vec<(String, String)>,
    // None before the first transaction and after one that failed.
    connection: Mutex<Option<Connection>>,
}

impl Writer {
    /// Opens a file that is there, with these settings on each connection, such
    /// as `("synchronous", "NORMAL")`.
    pub fn open(path: &Path, pragmas: &[(&str, &str)]) -> Result<Self, Error> {
        let writer = Self {
            path: path.to_owned(),
            pragmas: pragmas
                .iter()
                .map(|(name, value)| ((*name).to_owned(), (*value).to_owned()))
                .collect(),
            connection: Mutex::default(),
        };
        let connection = writer.connect()?;
        *writer.held() = Some(connection);
        Ok(writer)
    }

    /// Runs the work in one transaction. When the work fails, nothing of it is
    /// in the file. The work can use `prepare_cached`, which keeps the compiled
    /// statement for the next transaction.
    ///
    /// The transaction starts with `BEGIN IMMEDIATE`. One that reads before it
    /// writes would fail when another program wrote in between, and waiting
    /// would not help.
    pub fn write<T>(&self, work: impl FnOnce(&Connection) -> Result<T, Error>) -> Result<T, Error> {
        let mut held = self.held();
        // A connection goes back only after a commit. After an error or a
        // panic it closes, and SQLite rolls back what it had open.
        let mut connection = match held.take() {
            Some(connection) => connection,
            None => self.connect()?,
        };
        let transaction = connection.transaction_with_behavior(TransactionBehavior::Immediate)?;
        let done = work(&transaction)?;
        transaction.commit()?;
        *held = Some(connection);
        Ok(done)
    }

    fn held(&self) -> std::sync::MutexGuard<'_, Option<Connection>> {
        self.connection
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }

    fn connect(&self) -> Result<Connection, Error> {
        let pragmas: Vec<(&str, &str)> = self
            .pragmas
            .iter()
            .map(|(name, value)| (name.as_str(), value.as_str()))
            .collect();
        Ok(connection::open(&self.path, &pragmas)?)
    }
}
