//! The catalog: the rows of its tables, what a walk or a fact writes, and the queries that find the
//! work that is left.
//!
//! A program writes the copy of the catalog on its node, and sqlite-operator brings the edits to
//! the others.

pub mod days;
pub mod fact;
pub mod files;
pub mod franchises;
pub mod gaps;
pub mod handoff;
pub mod identity;
pub mod items;
pub mod marks;
pub mod people;
pub mod runs;
pub mod sweep;
pub mod table;
pub mod titles;

use std::path::Path;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use sqlite_client::rusqlite::types::{FromSql, Value};
use sqlite_client::rusqlite::{Connection, params_from_iter};
use sqlite_client::{Cursor, Error, Options, Paced, Stop, Store, Written};

use crate::Program;
use crate::ending::Ending;
use marks::Marks;
use table::{Row, Statement, Table};

/// Every table with rows of a library. A table of the schema that is not here keeps the rows of a
/// Library that somebody deletes.
pub static TABLES: [&Table; 24] = [
    &items::ALIASES,
    &people::CREDITS,
    &titles::TRAILERS,
    &items::MOVIES,
    &items::SETS,
    &items::SERIES,
    &items::EPISODES,
    &files::FILE_ITEMS,
    &files::STREAMS,
    &files::MARKS,
    &files::DIALOGUE,
    &files::FILES,
    &titles::ATTEMPTS,
    &titles::GENRES,
    &titles::THEMES,
    &people::CONTRIBUTOR_ALIASES,
    &people::CONTRIBUTOR_IDS,
    &people::CONTRIBUTOR_MERGES,
    &people::CONTRIBUTORS,
    &franchises::FRANCHISE_MEMBERS,
    &franchises::FRANCHISE_RUNS,
    &franchises::FRANCHISES,
    &runs::TALLIES,
    &runs::RUNS,
];

/// The most statements of one transaction. The edits of a transaction go to the other nodes
/// together, so a large one holds up the other programs.
const BATCH: usize = 500;

/// The directory of the catalog's `Database`, and the file for the marks of a walk, which the
/// containers of one Job share.
pub const DATABASE_VARIABLE: &str = "LIBRARY_CATALOG_DATABASE";
pub const MARKS_VARIABLE: &str = "LIBRARY_WALK_MARKS";
/// How long a container waits for the edits of the other nodes, and for its own to be safe there.
pub const SYNC_VARIABLE: &str = "SYNC_TIMEOUT";
pub const HANDOFF_VARIABLE: &str = "HANDOFF_TIMEOUT";
/// The first copy of a catalog, and the first walk of a library, take this long at most.
pub const LONGEST_WAIT: Duration = Duration::from_secs(30 * 60);

/// The catalog of this container. Its clones are the same one, for any number of threads.
#[derive(Clone)]
pub struct Catalog {
    store: Store,
    marks: Option<Arc<Marks>>,
    paced: Option<Arc<Mutex<Paced>>>,
    stop: Stop,
    /// The copy in which the Job began, once [`Catalog::catch_up`] knows it.
    site: Arc<Mutex<Option<i64>>>,
}

/// The end of the program as the client of the catalog takes it.
pub fn stop_at(ending: &Ending) -> Result<Stop, String> {
    let stop = Stop::new()
        .map_err(|error| format!("could not make the end of the catalog's waits: {error}"))?;
    let (told, ending) = (stop.clone(), ending.clone());
    std::thread::Builder::new()
        .name("ending".to_owned())
        .stack_size(64 * 1024)
        .spawn(move || {
            // Without a deadline and without files, only the end is an answer.
            let _ = ending.wait_for(&[], None);
            told.stop();
        })
        .map_err(|error| format!("could not start the thread that waits for the end: {error}"))?;
    Ok(stop)
}

impl Catalog {
    /// Opens the catalog that the environment names.
    pub fn of_the_container(program: &Program) -> Result<Self, String> {
        let directory = program
            .environment
            .required(DATABASE_VARIABLE, "the directory of the catalog's Database")?;
        let marks = program
            .environment
            .given(MARKS_VARIABLE)
            .filter(|path| !path.is_empty());
        Self::open(Path::new(directory), marks.map(Path::new), &program.ending)
    }

    /// Opens the catalog in the volume of a `Database`. A program that neither walks nor writes rows
    /// beside a walk has no file for marks.
    pub fn open(directory: &Path, marks: Option<&Path>, ending: &Ending) -> Result<Self, String> {
        let stop = stop_at(ending)?;
        let held = marks.map(Marks::open).transpose()?;
        let options = Options {
            attach: marks.map(Path::to_owned),
            ..Options::default()
        };
        let store =
            Store::open("the catalog", directory, options).map_err(|error| error.to_string())?;
        Ok(Self {
            store,
            marks: held.map(Arc::new),
            paced: None,
            stop,
            site: Arc::default(),
        })
    }

    /// The same catalog for the walk, which writes so much that it waits now and then until the other
    /// nodes have it. Otherwise the edits of every other program would wait behind it.
    pub fn paced(&self) -> Self {
        Self {
            paced: Some(Arc::new(Mutex::new(self.store.paced()))),
            ..self.clone()
        }
    }

    pub fn store(&self) -> &Store {
        &self.store
    }

    pub fn stop(&self) -> &Stop {
        &self.stop
    }

    /// Runs the statements, in transactions of at most 500. An error leaves the transactions before
    /// it in the catalog.
    pub fn apply(&self, statements: &[Statement]) -> Result<Written, Error> {
        let mut all = Written::default();
        for batch in statements.chunks(BATCH) {
            let (_, written) = self.transact(|connection| {
                for statement in batch {
                    statement.run(connection)?;
                }
                Ok(())
            })?;
            all = all.and(written);
        }
        Ok(all)
    }

    /// Writes rows, each only where it differs from the one that is there.
    pub fn write(&self, rows: Vec<Row>) -> Result<Written, Error> {
        let statements: Vec<Statement> = rows.into_iter().map(Statement::from).collect();
        self.apply(&statements)
    }

    /// Runs work of the caller in one transaction.
    pub fn transact<T>(
        &self,
        work: impl FnOnce(&Connection) -> Result<T, Error>,
    ) -> Result<(T, Written), Error> {
        match &self.paced {
            Some(paced) => paced
                .lock()
                .unwrap_or_else(PoisonError::into_inner)
                .write(&self.stop, work),
            None => self.store.write(work),
        }
    }

    /// Runs a read. It must not read again inside the closure, because there is one connection for
    /// all reads.
    pub fn read<T>(&self, work: impl FnOnce(&Connection) -> Result<T, Error>) -> Result<T, Error> {
        self.store.read(work).map(|(read, _)| read)
    }

    /// The first column of every row.
    pub fn column<T: FromSql>(&self, sql: &str, params: &[Value]) -> Result<Vec<T>, Error> {
        self.read(|connection| {
            let mut statement = connection.prepare_cached(sql)?;
            let rows = statement.query_map(params_from_iter(params), |row| row.get(0))?;
            Ok(rows.collect::<Result<_, _>>()?)
        })
    }

    /// The one number of a count.
    pub fn count(&self, sql: &str, params: &[Value]) -> Result<i64, Error> {
        self.read(|connection| {
            Ok(connection
                .prepare_cached(sql)?
                .query_row(params_from_iter(params), |row| row.get(0))?)
        })
    }

    /// Marks rows as ones that the volume holds, so the prune of a walk beside this keeps them. The
    /// marks go before the rows: a prune can come between the two, and a mark without a row costs
    /// nothing.
    pub fn mark(&self, rows: &[Row], epoch: i64) -> Result<(), String> {
        let names: Vec<String> = rows.iter().filter_map(Row::mark).collect();
        self.marks()?.mark(&names, epoch)
    }

    /// The marks of the walk.
    pub fn marks(&self) -> Result<&Marks, String> {
        self.marks
            .as_deref()
            .ok_or_else(|| format!("{MARKS_VARIABLE} is unset, and a walk keeps its marks there"))
    }

    /// Waits until this copy has every edit that was safe on other nodes, before a container reads
    /// the catalog: a gap in an older copy is work that is not there. It also notes which copy the
    /// Job works in.
    pub fn catch_up(&self, within: Duration) -> Result<(), String> {
        let caught_up = self.caught_up(within)?;
        let began = match &self.marks {
            Some(marks) => marks.copy_of_the_job(caught_up.site)?,
            None => caught_up.site,
        };
        *self.site.lock().unwrap_or_else(PoisonError::into_inner) = Some(began);
        same_copy(began, caught_up.site)
    }

    fn caught_up(&self, within: Duration) -> Result<Cursor, String> {
        self.store.catch_up(&self.stop.within(within)).map_err(|error| match error.ended() {
            Some(sqlite_client::Ended::Deadline) => format!(
                "the catalog of this node did not get the edits of the others within {}: {error}",
                spoken(within)
            ),
            _ => error.to_string(),
        })
    }

    /// Fails when the copy is not the one in which the Job began. sqlite-operator can put another one
    /// in the place of a damaged one, and the rows that the Job wrote before can be gone then. The
    /// Job fails, and Kubernetes starts it again.
    pub fn same_copy(&self) -> Result<(), String> {
        let Some(began) = *self.site.lock().unwrap_or_else(PoisonError::into_inner) else {
            return Ok(());
        };
        let (_, now) = self
            .store
            .read(|_| Ok(()))
            .map_err(|error| error.to_string())?;
        same_copy(began, now.site)
    }
}

fn same_copy(began: i64, now: i64) -> Result<(), String> {
    if began == now {
        return Ok(());
    }
    Err(format!(
        "the Job began in the copy {began} of the catalog and is in the copy {now} now, so it has to start again"
    ))
}

/// A time as a message says it, such as `30m0s`, which is how the manifests write it.
pub(crate) fn spoken(length: Duration) -> String {
    let seconds = length.as_secs();
    match (seconds / 3600, seconds / 60 % 60, seconds % 60) {
        (0, 0, seconds) => format!("{seconds}s"),
        (0, minutes, seconds) => format!("{minutes}m{seconds}s"),
        (hours, minutes, seconds) => format!("{hours}h{minutes}m{seconds}s"),
    }
}

#[cfg(test)]
mod tests;
