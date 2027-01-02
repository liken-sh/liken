//! Keeps a program that writes very many rows from holding up everyone else who
//! writes the same `Database`.
//!
//! An import writes hundreds of thousands of rows, one transaction right after
//! the other. The agent then sends the edits of every program later and later,
//! because each has to wait behind the rows of the import. In an import of
//! 200,000 rows on three nodes of 1 GB, one edit in a hundred of another program
//! took 8 to 12 seconds until it was safe. With a pause after every 5,000 rows
//! it took about 2 seconds, and the rows of the import were all safe at most a
//! fifth later.

use std::time::Duration;

use rusqlite::Connection;

use crate::edits::Written;
use crate::error::{Ended, Error};
use crate::stop::Stop;
use crate::store::Store;

// How many edits a program makes before it waits until they are safe, and how
// long it waits. Without enough other nodes no edit gets safe, and the program
// then goes on without pauses.
const EDITS: i64 = 5000;
const WAIT: Duration = Duration::from_secs(10);

/// The writes of one thread, with a wait after every 5,000 edits. From
/// [`Store::paced`].
#[derive(Debug)]
pub struct Paced {
    store: Store,
    since: Written,
    unpaced: bool,
    wait: Duration,
}

impl Paced {
    pub(crate) fn new(store: Store) -> Self {
        Self {
            store,
            since: Written::default(),
            unpaced: false,
            wait: WAIT,
        }
    }

    /// [`Store::write`], and the wait when it is time for one. A stop of the
    /// program ends the wait, and the write is in the copy all the same.
    pub fn write<T>(
        &mut self,
        stop: &Stop,
        work: impl FnOnce(&Connection) -> Result<T, Error>,
    ) -> Result<(T, Written), Error> {
        let (done, written) = self.store.write(work)?;
        if !self.unpaced {
            self.since = self.since.and(written);
            if self.since.through - self.since.from >= EDITS {
                self.wait_for_edits(stop);
            }
        }
        Ok((done, written))
    }

    // A program that needs to know asks for all of its rows once more at its
    // end, so an answer about lost ones is not needed here.
    fn wait_for_edits(&mut self, stop: &Stop) {
        let waited = self
            .store
            .wait_durable(&self.since, &|_| false, &stop.within(self.wait));
        self.unpaced = waited.is_err_and(|error| error.ended() == Some(Ended::Deadline));
        self.since = Written::default();
    }
}

#[cfg(test)]
mod tests {
    use std::time::Duration;

    use sqlite_clienttest::Database;

    use super::*;
    use crate::store::Options;

    const SCHEMA: &str = include_str!("../testdata/example.sql");

    fn write_films(paced: &mut Paced, stop: &Stop, first: i64, count: i64) -> Written {
        paced
            .write(stop, |c| {
                let mut insert =
                    c.prepare_cached("INSERT INTO plays (id, position) VALUES (?1, 0)")?;
                for film in first..first + count {
                    insert.execute([format!("film-{film}")])?;
                }
                Ok(())
            })
            .unwrap()
            .1
    }

    fn paced(database: &Database) -> Paced {
        let store = Store::open("the progress store", database.dir(), Options::default()).unwrap();
        let mut paced = store.paced();
        paced.wait = Duration::from_millis(50);
        paced
    }

    #[test]
    fn a_wait_comes_after_enough_edits() {
        let database = Database::new(SCHEMA);
        let (mut paced, stop) = (paced(&database), Stop::new().unwrap());

        write_films(&mut paced, &stop, 0, EDITS - 1);
        assert_eq!(database.agent().waits(), 0);
        write_films(&mut paced, &stop, EDITS, 1);
        assert_eq!(database.agent().waits(), 1);
        write_films(&mut paced, &stop, EDITS + 1, 1);
        assert_eq!(database.agent().waits(), 1);
    }

    #[test]
    fn without_enough_nodes_there_is_one_wait() {
        let database = Database::new(SCHEMA);
        database.agent().hold();
        let (mut paced, stop) = (paced(&database), Stop::new().unwrap());

        write_films(&mut paced, &stop, 0, EDITS);
        let last = write_films(&mut paced, &stop, EDITS, EDITS);

        assert_eq!(database.agent().waits(), 1);
        assert_eq!(last.through, 2 * EDITS);
    }
}
