// The reads over the themes table: how much of each theme the catalog
// holds, the films and series of one theme, and its episodes. The scan
// writes a row only for a member, so no read here looks at the points to
// decide what belongs.

use std::collections::HashMap;

use rusqlite::Connection;

use super::{collect, item, item_table, recent};
use crate::catalog::theme::{Held, Member, Theme};

/// How much of each theme the catalog holds, in the order of the keys. An
/// agent that has not loaded the schema with the table yet holds no theme.
pub fn held(connection: &Connection) -> rusqlite::Result<Vec<Held>> {
    // A statement over a table that is not there fails, and a failed read
    // closes the connection and drops the plays kept with it.
    let tables = "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'themes'";
    if collect(connection, tables, &[], |_| Ok(()))?.is_empty() {
        return Ok(Vec::new());
    }
    let sql = "SELECT theme, MAX(name), MAX(season), \
                      SUM(kind IN ('movies', 'series')), SUM(kind = 'episodes') \
               FROM themes GROUP BY theme ORDER BY theme";
    collect(connection, sql, &[], |row| {
        Ok(Held {
            theme: Theme {
                slug: row.get(0)?,
                name: row.get(1)?,
            },
            seasonal: row.get::<_, i64>(2)? != 0,
            titles: row.get::<_, i64>(3)?.max(0) as u64,
            episodes: row.get::<_, i64>(4)?.max(0) as u64,
        })
    })
}

/// The films and the series of one theme across every library, in no order.
pub fn titles(
    connection: &Connection,
    theme: &str,
    kinds: &HashMap<String, String>,
) -> rusqlite::Result<Vec<Member>> {
    let mut found = Vec::new();
    for (library, kind) in kinds {
        let Some(table) = item_table(kind) else {
            continue;
        };
        found.extend(collect(
            connection,
            &titles_sql(table),
            &[&library, &theme, &kind],
            |row| {
                Ok(Member {
                    points: row.get(item::WIDTH + 1)?,
                    key: row.get(item::WIDTH + 2)?,
                    rating: item::score(row, item::WIDTH + 3)?,
                    slot: crate::catalog::Slot {
                        seasons: row.get(item::WIDTH)?,
                        ..crate::catalog::Slot::of(library, kind, item::title(row)?)
                    },
                })
            },
        )?);
    }
    Ok(found)
}

fn titles_sql(table: &str) -> String {
    format!(
        "SELECT {columns}, {seasons} AS seasons, themes.score, {table}.sort_key, {rating} \
         FROM themes JOIN {table} ON {table}.library = themes.library \
         AND {table}.id = themes.item \
         WHERE themes.library = ?1 AND themes.theme = ?2 AND themes.kind = ?3",
        columns = item::COLUMNS,
        seasons = item::seasons(table),
        rating = item::SCORE,
    )
}

/// The episodes of one theme across every library, in no order. `stills` is
/// whether each carries its own still, for a strip, or the poster of its
/// series, for a wall, where every slot is a poster.
pub fn episodes(
    connection: &Connection,
    theme: &str,
    stills: bool,
    kinds: &HashMap<String, String>,
) -> rusqlite::Result<Vec<Member>> {
    let mut found = Vec::new();
    for library in kinds.keys() {
        found.extend(collect(
            connection,
            &episodes_sql(),
            &[&library, &theme],
            |row| {
                let candidate = recent::candidate(row)?;
                Ok(Member {
                    points: row.get(recent::WIDTH)?,
                    key: row.get(recent::WIDTH + 1)?,
                    rating: None,
                    slot: candidate.alone(stills),
                })
            },
        )?);
    }
    Ok(found)
}

fn episodes_sql() -> String {
    format!(
        "SELECT {columns}, episodes.library, episodes.added, 'episodes', {series}, \
                themes.score, series.sort_key || episodes.sort_key \
         FROM themes JOIN episodes ON episodes.library = themes.library \
         AND episodes.id = themes.item \
         JOIN series ON series.library = episodes.library AND series.id = episodes.series \
         WHERE themes.library = ?1 AND themes.theme = ?2 AND themes.kind = 'episodes'",
        columns = recent::EPISODE_COLUMNS,
        series = recent::IN_SERIES,
    )
}

/// The plan SQLite takes for the two reads of one theme, one line per step,
/// which the plan test reads.
#[cfg(test)]
pub fn plans(connection: &Connection) -> rusqlite::Result<Vec<String>> {
    let explain = |sql: String| format!("EXPLAIN QUERY PLAN {sql}");
    let mut lines = collect(
        connection,
        &explain(titles_sql("movies")),
        &[&"", &"", &"movies"],
        |row| row.get(3),
    )?;
    lines.extend(collect(
        connection,
        &explain(episodes_sql()),
        &[&"", &""],
        |row| row.get(3),
    )?);
    Ok(lines)
}
