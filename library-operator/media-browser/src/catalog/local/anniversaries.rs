// The read behind the anniversaries: every film whose release date falls
// in one of the runs of days an anniversary near today can come from.
// Each run is one range of the `movies (library, released)` index, and
// `catalog/anniversary.rs` decides which of those films reach one.

use rusqlite::Connection;

use super::{collect, item};
use crate::catalog::draw::Date;
use crate::catalog::{Slot, anniversary};

// The runs arrive as one JSON array of pairs, so the statement is the same
// whatever their number. The CROSS JOINs hold the order of the loops: the
// libraries, the runs, and then the index.
const SQL: &str = "\
SELECT {columns}, library FROM (SELECT DISTINCT library AS held FROM movies) \
CROSS JOIN json_each(?1) AS run \
CROSS JOIN movies INDEXED BY movies_library_released \
  ON movies.library = held \
 AND movies.released BETWEEN run.value ->> 0 AND run.value ->> 1";

fn sql() -> String {
    // `json_each` has an `id` column of its own.
    SQL.replace("{columns}", &item::COLUMNS.replacen("id,", "movies.id,", 1))
}

/// The films that reach an anniversary near today, nearest first.
pub fn titles(connection: &Connection, today: Date) -> rusqlite::Result<Vec<Slot>> {
    let runs = serde_json::json!(anniversary::runs(today)).to_string();
    let slots = collect(connection, &sql(), &[&runs], |row| {
        let library: String = row.get(item::WIDTH)?;
        Ok(Slot::of(&library, "movies", item::title(row)?))
    })?;
    Ok(anniversary::ordered(slots, today))
}

/// The plan SQLite takes for the read, one line per step, which the plan
/// test reads.
#[cfg(test)]
pub fn plan(connection: &Connection) -> rusqlite::Result<Vec<String>> {
    collect(
        connection,
        &format!("EXPLAIN QUERY PLAN {}", sql()),
        &[&"[]"],
        |row| row.get(3),
    )
}
