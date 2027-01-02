//! A copy of a `Database`, as a program opens it.

use std::path::{Path, PathBuf};
use std::sync::Arc;

use rusqlite::Connection;

use crate::agent::Agent;
use crate::changes::Changes;
use crate::durable::{self, WriteAgain};
use crate::edits::{Cursor, Row, Written};
use crate::error::{Cause, Error};
use crate::paced::Paced;
use crate::readers::Readers;
use crate::stop::Until;
use crate::writer::Writer;

/// The names of the files in the volume of a `Database`.
pub const FILE: &str = "database.sqlite";
pub const SOCKET: &str = "notify.sock";

/// The reason of the agent when the copy got another site after a write.
const SITE_CHANGED: &str = "SiteChanged";

/// What a program chooses when it opens a copy.
#[derive(Clone, Debug)]
pub struct Options {
    /// How many reads can run at the same time. Each needs a few MiB. A read
    /// that finds none free waits, so a read must not start another one while it
    /// takes its rows, unless there is room for both.
    pub readers: usize,
    /// Another SQLite file that each read can join, under the name `attached`.
    pub attach: Option<PathBuf>,
}

impl Default for Options {
    fn default() -> Self {
        Self {
            readers: 1,
            attach: None,
        }
    }
}

/// The copy of a `Database` in the volume of a pod. Its clones are the same
/// store, for any number of threads.
///
/// The program must not run as root, because root can delete the log of the
/// file, and that damages the copy of the node.
#[derive(Clone, Debug)]
pub struct Store {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    name: String,
    writer: Writer,
    readers: Readers,
    agent: Agent,
}

impl Store {
    /// Opens the copy in the volume at `dir`. The name is how errors name the
    /// store, such as `the catalog`. A volume that is not there is an error
    /// now, and not at the first write.
    pub fn open(name: &str, dir: &Path, options: Options) -> Result<Self, Error> {
        Self::try_open(name, dir, options).map_err(|error| error.during(&format!("opening {name}")))
    }

    fn try_open(name: &str, dir: &Path, options: Options) -> Result<Self, Error> {
        let path = dir.join(FILE);
        // NORMAL waits for no disk at a commit. The agent waits for the disk
        // itself before an edit leaves this node, so a wait promises the same
        // as with FULL.
        let writer = Writer::open(&path, &[("synchronous", "NORMAL")])?;
        let readers = Readers::new(path, options.attach, options.readers);
        readers.read(|connection| Ok(Cursor::of(connection)?))?;
        Ok(Self {
            inner: Arc::new(Inner {
                name: name.to_owned(),
                writer,
                readers,
                agent: Agent::new(dir.join(SOCKET)),
            }),
        })
    }

    /// Runs the work in one transaction, and names its edits. When the work
    /// fails, nothing of it is in the file. [`Writer::write`] says more.
    pub fn write<T>(
        &self,
        work: impl FnOnce(&Connection) -> Result<T, Error>,
    ) -> Result<(T, Written), Error> {
        // The states before and after are inside the transaction, so the edits
        // between them are those of this write.
        let named = |connection: &Connection| {
            let before = Cursor::of(connection)?;
            let done = work(connection)?;
            let after = Cursor::of(connection)?;
            let written = Written {
                site: after.site,
                from: before.seq,
                through: after.seq,
            };
            Ok((done, written))
        };
        self.inner
            .writer
            .write(named)
            .map_err(|error| self.during("writing to", error))
    }

    /// Runs the work in one transaction that only reads. The cursor is the state
    /// that it saw, for a later [`Store::changes`].
    pub fn read<T>(
        &self,
        work: impl FnOnce(&Connection) -> Result<T, Error>,
    ) -> Result<(T, Cursor), Error> {
        self.inner
            .readers
            .read(|connection| {
                let seen = Cursor::of(connection)?;
                Ok((work(connection)?, seen))
            })
            .map_err(|error| self.during("reading", error))
    }

    /// Returns once this copy has every edit that was safe on other nodes at the
    /// time of the call, and says which copy that is.
    pub fn catch_up(&self, until: &Until) -> Result<Cursor, Error> {
        loop {
            let (_, before) = self.read(|_| Ok(()))?;
            self.inner
                .agent
                .catch_up(until)
                .map_err(|error| self.during("the copy of", error))?;
            let (_, after) = self.read(|_| Ok(()))?;
            // When the copy became another one meanwhile, nobody knows which of
            // the two the agent spoke of.
            if after.site == before.site {
                return Ok(after);
            }
        }
    }

    /// Returns once the edits of a write are safe on other nodes. For a write
    /// that changed nothing, it waits for everything that the copy held then,
    /// because the edit that wrote those rows before may not be safe yet.
    ///
    /// An error with [`Error::write_again`] says that rows of the caller may not
    /// stay as the caller wrote them. `own` says which rows are the caller's,
    /// because the agent can also name rows that this write has nothing to do
    /// with.
    pub fn wait_durable(
        &self,
        written: &Written,
        own: &dyn Fn(&Row) -> bool,
        until: &Until,
    ) -> Result<(), Error> {
        let named = if *written == Written::default() {
            self.read(|_| Ok(()))?.1.unchanged()
        } else {
            *written
        };
        let again = match self.inner.agent.wait(named, until) {
            Ok(doubts) => WriteAgain::about(doubts, own),
            Err(error) if site_changed(&error) => Some(WriteAgain::default()),
            Err(error) => return Err(self.during("whether a write is safe in", error)),
        };
        again.map_or(Ok(()), |again| Err(self.during("a write to", again.into())))
    }

    /// Returns once the rows of a write are safe on other nodes, and writes them
    /// again where that is needed, two times at most. All repeats share the
    /// deadline.
    ///
    /// `again` runs in place of the first transaction. It decides anew which of
    /// its contents the program still wants, and it writes those also where the
    /// row has them already: that changes nothing in a sound row, and in a
    /// damaged one it makes the contents an edit that no older one replaces. A
    /// row that has to stay deleted needs an insert before its delete for the
    /// same reason. It gets the rows of the program that the agent named.
    pub fn until_durable(
        &self,
        written: &Written,
        own: &dyn Fn(&Row) -> bool,
        again: impl FnMut(&[Row]) -> Result<Written, Error>,
        until: &Until,
    ) -> Result<(), Error> {
        let wait = |written| self.wait_durable(&written, own, until);
        durable::until_durable(*written, wait, again)
    }

    /// Writes of one thread that do not hold up the other programs, for a
    /// program that writes very many rows.
    pub fn paced(&self) -> Paced {
        Paced::new(self.clone())
    }

    /// The changes of these tables past the cursor, whoever makes them. With no
    /// table, every change of the copy counts.
    pub fn changes(&self, tables: &[&str], since: Cursor) -> Changes {
        Changes::new(self.clone(), self.inner.agent.follow(), tables, since)
    }

    pub(crate) fn during(&self, doing: &str, error: Error) -> Error {
        error.during(&format!("{doing} {}", self.inner.name))
    }
}

fn site_changed(error: &Error) -> bool {
    matches!(error.cause(), Cause::Refused { reason, .. } if reason == SITE_CHANGED)
}
