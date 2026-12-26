// The changes of a progress store that is a Database. The file names each row
// that changed, a deleted one too, so the browser reads again what those plays
// and presses changed and nothing else, as with the streams of a Corrosion
// agent.

use std::path::PathBuf;
use std::sync::Arc;

use rusqlite::Transaction;

use super::{File, run};
use crate::catalog::Change;
use crate::catalog::local::clock::Clock;
use crate::catalog::local::updates::{Row, Shared};

/// The tables of the store that name a play or a press, each with its key.
pub(super) const TABLES: [(&str, &[&str]); 5] = [
    ("plays", &["play"]),
    ("play_people", &["play", "person"]),
    ("play_aliases", &["play", "provider"]),
    ("recommendations", &["recommendation"]),
    (
        "recommendation_people",
        &["recommendation", "recommender", "recipient"],
    ),
];

/// Start the thread. It reads the state of the file before it returns, as the
/// one of the catalog does.
pub(in crate::catalog::local) fn follow(
    shared: Arc<Shared>,
    database: PathBuf,
    socket: PathBuf,
    clock: impl Clock,
) {
    let mut file = File::new(database);
    let _ = file.rows();
    let changed = shared.clone();
    run(shared, socket, clock, move || match file.rows() {
        Some(rows) => rows.into_iter().for_each(|row| changed.name(row)),
        None => changed.mark(Change::Progress),
    });
}

impl File {
    // The rows that changed since the last call, and nothing when it can be any
    // of them, so the browser reads all progress.
    fn rows(&mut self) -> Option<Vec<Row>> {
        self.read(|snapshot, after| after.map(|after| since(snapshot, after)).transpose())
            .ok()
            .flatten()
    }
}

fn since(snapshot: &Transaction, after: i64) -> rusqlite::Result<Vec<Row>> {
    let mut rows = Vec::new();
    for (table, key) in TABLES {
        let mut changed = snapshot.prepare_cached(&format!(
            "SELECT liken_dead, {} FROM liken_sync_{table} WHERE liken_seq > ?1",
            key.join(", ")
        ))?;
        let found = changed.query_map([after], |row| {
            let key = (1..=key.len())
                .map(|column| row.get(column))
                .collect::<rusqlite::Result<Vec<String>>>()?;
            Ok(Row::of(table, row.get(0)?, key))
        })?;
        for row in found {
            rows.extend(row?);
        }
    }
    Ok(rows)
}

#[cfg(test)]
mod tests;
