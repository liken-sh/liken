//! How many rows each table of the store has. A screen compares its own copy with it, and shows how
//! much of the store has arrived.

use std::collections::BTreeMap;
use std::time::Duration;

use progress::{Message, Totals};
use sqlite_client::{Cursor, Error, Stop, Store};

use super::history::TABLES;
use crate::clock::Clock;
use crate::ending::{Ended, Ending};
use crate::log::Log;

/// A position is written every second while a film plays, and one count is enough for ten of them. It
/// is also the pause after a failure.
const PAUSE: Duration = Duration::from_secs(10);

/// Counts the rows now and after each change, and gives each new count to `publish`, until the end.
pub fn follow(
    store: &Store,
    log: &Log,
    clock: &Clock,
    ending: &Ending,
    stop: &Stop,
    publish: impl Fn(Vec<u8>),
) -> Result<(), Ended> {
    let mut latest = None;
    let mut changes = store.changes(&TABLES.map(|(table, _)| table), Cursor::default());
    loop {
        match count(store) {
            Ok(tables) => {
                if let Some(payload) = news(&mut latest, tables) {
                    publish(payload);
                }
                if let Err(error) = changes.next(&stop.only()) {
                    ending.check()?;
                    log.line(&format!("could not follow the progress store: {error}"));
                }
            }
            Err(error) => {
                ending.check()?;
                log.line(&format!("could not count the rows of the store: {error}"));
            }
        }
        clock.wait(ending, PAUSE)?;
    }
}

fn count(store: &Store) -> Result<BTreeMap<String, u64>, Error> {
    let counts = TABLES.map(|(table, _)| format!("SELECT '{table}', count(*) FROM {table}"));
    let (tables, _) = store.read(|connection| {
        let mut read = connection.prepare_cached(&counts.join(" UNION ALL "))?;
        let rows = read.query_map([], |row| {
            Ok((row.get(0)?, row.get::<_, i64>(1)?.unsigned_abs()))
        })?;
        Ok(rows.collect::<Result<_, _>>()?)
    })?;
    Ok(tables)
}

// The message for a count that differs from the last one. A store that is empty at the start says
// nothing, and the count that the broker has stays. An empty one later had its rows deleted.
fn news(latest: &mut Option<Vec<u8>>, tables: BTreeMap<String, u64>) -> Option<Vec<u8>> {
    if latest.is_none() && tables.values().all(|rows| *rows == 0) {
        return None;
    }
    let payload = Totals { tables }.payload();
    if latest.as_ref() == Some(&payload) {
        return None;
    }
    *latest = Some(payload.clone());
    Some(payload)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_count_is_told_when_it_is_new() {
        let mut latest = None;
        let mut told = |plays| {
            news(&mut latest, BTreeMap::from([("plays".to_owned(), plays)]))
                .map(|payload| String::from_utf8(payload).unwrap())
        };
        let of = |plays| Some(format!(r#"{{"tables":{{"plays":{plays}}}}}"#));
        let cases = [(0, None), (2, of(2)), (2, None), (3, of(3)), (0, of(0))];
        for (plays, expected) in cases {
            assert_eq!(told(plays), expected, "{plays}");
        }
    }
}
