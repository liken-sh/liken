// The episodes the catalog holds of each series the kept plays name, which
// the series rule in `catalog/progress/seen/series.rs` takes a share of.
// The read runs once for each series the plays name, and not once over the
// whole episodes table: a count of every series' episodes walks every row
// of a series library, and the plays never name most of them.

use std::collections::BTreeSet;

use rusqlite::Connection;

use crate::catalog::Work;
use crate::catalog::progress::seen::HeldEpisodes;

// The statement names the aired-order index, which holds both numbers, so
// each series is one search of it and the table is never read.
const HELD: &str = "SELECT season, episode \
                    FROM episodes INDEXED BY episodes_library_series_season_episode \
                    WHERE library = ?1 AND series = ?2";

/// The (season, episode) of every episode the catalog holds of each of
/// these series. A series the catalog does not hold answers an empty set.
pub fn held(connection: &Connection, series: &BTreeSet<Work>) -> rusqlite::Result<HeldEpisodes> {
    let mut statement = connection.prepare(HELD)?;
    series
        .iter()
        .map(|work| {
            let episodes = statement
                .query_map([&work.0, &work.1], |row| Ok((row.get(0)?, row.get(1)?)))?
                .collect::<rusqlite::Result<BTreeSet<(i64, i64)>>>()?;
            Ok((work.clone(), episodes))
        })
        .collect()
}

/// The lines of SQLite's plan for the read of one series, so a test checks
/// how it finds its rows.
#[cfg(test)]
pub fn plan(connection: &Connection) -> rusqlite::Result<Vec<String>> {
    super::collect(
        connection,
        &format!("EXPLAIN QUERY PLAN {HELD}"),
        &[&"test/shows", &"series:1"],
        |row| row.get(3),
    )
}
