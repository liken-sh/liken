//! How the recorder gets its store. Until it has the store it listens to nothing: the broker keeps the
//! retained messages, and the operator reads from the report of the store why nothing is recorded.

use std::path::Path;
use std::time::Duration;

use sqlite_client::{Cursor, Error, Options, Stop, Store};

use super::Settings;
use crate::Program;
use crate::ending::Ended;

const RETRY: Duration = Duration::from_secs(10);

/// Tries until the copy is open and has every row that was safe on another node.
pub fn open(program: &Program, settings: &Settings, stop: &Stop) -> Result<Store, Ended> {
    let mut opened = None;
    loop {
        match caught_up(&mut opened, settings, stop) {
            Ok(store) => return Ok(store),
            Err(error) => {
                program.ending.check()?;
                program.log.line(&format!(
                    "waiting for the Database {}: {error}",
                    settings.database
                ));
            }
        }
        program.clock.wait(&program.ending, RETRY)?;
    }
}

fn caught_up(opened: &mut Option<Store>, settings: &Settings, stop: &Stop) -> Result<Store, Error> {
    let store = match opened {
        Some(store) => store,
        None => opened.insert(Store::open(
            "the progress store",
            Path::new(&settings.directory),
            Options {
                // The recorder reads in the same minute as the count of the rows.
                readers: 2,
                ..Options::default()
            },
        )?),
    };
    store.catch_up(&stop.only())?;
    Ok(store.clone())
}

/// Returns once the Database has a play. The import writes all rows in one transaction, so the
/// Database then has every row. `waiting` runs when it finds no play for the first time.
pub fn wait_for_import(
    program: &Program,
    settings: &Settings,
    store: &Store,
    stop: &Stop,
    waiting: impl Fn(),
) -> Result<(), Ended> {
    let mut changes = store.changes(&["plays"], Cursor::default());
    // A change whose read failed is read again, because no other change may come.
    let mut unread = false;
    let mut found = || {
        if !unread {
            changes.next(&stop.only())?;
            unread = true;
        }
        let found = has_a_play(store)?;
        unread = false;
        Ok::<_, Error>(found)
    };
    let mut told = false;
    loop {
        match found() {
            Ok(true) => return Ok(()),
            Ok(false) if told => {}
            Ok(false) => {
                told = true;
                waiting();
                program.log.line(&format!(
                    "recording nothing until the Database {} has the watch history",
                    settings.database
                ));
            }
            Err(error) => {
                program.ending.check()?;
                program.log.line(&format!(
                    "could not read the Database {}: {error}",
                    settings.database
                ));
                program.clock.wait(&program.ending, RETRY)?;
            }
        }
    }
}

fn has_a_play(store: &Store) -> Result<bool, Error> {
    let (held, _) = store.read(|connection| {
        Ok(connection
            .prepare("SELECT EXISTS (SELECT 1 FROM plays)")?
            .query_row([], |row| row.get(0))?)
    })?;
    Ok(held)
}
