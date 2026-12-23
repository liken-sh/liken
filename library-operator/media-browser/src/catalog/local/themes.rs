// The reads over the themes table: how much of each theme the catalog
// holds, the films and series of one theme, and its episodes. The scan
// writes a row only for a member, so no read here looks at the points to
// decide what belongs.

use std::collections::HashMap;

use rusqlite::Connection;

use super::{collect, item, item_table, order, recent};
use crate::catalog::theme::{Held, Member, Theme};
use crate::catalog::{Slot, Sort};

/// How much of each theme the catalog holds, in the order of the keys. It
/// counts the titles and not the rows, because a theme's rows can come in
/// before the titles they name, and a strip draws titles. An agent that has
/// not loaded the schema with the table yet holds no theme.
pub fn held(connection: &Connection) -> rusqlite::Result<Vec<Held>> {
    // A statement over a table that is not there fails, and a failed read
    // closes the connection and drops the plays kept with it.
    let tables = "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'themes'";
    if collect(connection, tables, &[], |_| Ok(()))?.is_empty() {
        return Ok(Vec::new());
    }
    let sql = "SELECT theme, MAX(name), MAX(season), \
                 SUM(CASE kind \
                   WHEN 'movies' THEN EXISTS (SELECT 1 FROM movies \
                     WHERE movies.library = themes.library AND movies.id = themes.item) \
                   WHEN 'series' THEN EXISTS (SELECT 1 FROM series \
                     WHERE series.library = themes.library AND series.id = themes.item) \
                   ELSE 0 END), \
                 SUM(kind = 'episodes' AND EXISTS (SELECT 1 FROM episodes \
                     JOIN series ON series.library = episodes.library \
                     AND series.id = episodes.series \
                     WHERE episodes.library = themes.library AND episodes.id = themes.item)) \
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
    let rating = item::scored(connection, true)?;
    let mut found = Vec::new();
    for (library, kind) in kinds {
        let Some(table) = item_table(kind) else {
            continue;
        };
        found.extend(collect(
            connection,
            &titles_sql(table, rating),
            &[&library, &theme, &kind],
            |row| {
                Ok(Member {
                    points: row.get(item::WIDTH + 1)?,
                    key: row.get(item::WIDTH + 2)?,
                    rating: item::score(row, item::WIDTH + 3)?,
                    slot: Slot {
                        seasons: row.get(item::WIDTH)?,
                        ..Slot::of(library, kind, item::title(row)?)
                    },
                })
            },
        )?);
    }
    Ok(found)
}

/// The slots of a subgenre in one of the plain orders, with the ties broken
/// as a genre's are, because the two stand side by side on the home page.
pub fn sorted(members: Vec<Member>, sort: Sort) -> Vec<Slot> {
    let mut found: Vec<(String, Slot)> = members
        .into_iter()
        .map(|member| {
            let score = member.rating.filter(|_| sort.rates());
            (
                member.key,
                Slot {
                    score,
                    ..member.slot
                },
            )
        })
        .collect();
    found.sort_by(|(key, slot), (other_key, other)| {
        order::compared(sort, (key, slot), (other_key, other))
            .then_with(|| slot.library.cmp(&other.library))
            .then_with(|| slot.id.cmp(&other.id))
    });
    found.into_iter().map(|(_, slot)| slot).collect()
}

fn titles_sql(table: &str, rating: &str) -> String {
    format!(
        "SELECT {columns}, {seasons} AS seasons, themes.score, {table}.sort_key, {rating} \
         FROM themes JOIN {table} ON {table}.library = themes.library \
         AND {table}.id = themes.item \
         WHERE themes.library = ?1 AND themes.theme = ?2 AND themes.kind = ?3",
        columns = item::COLUMNS,
        seasons = item::seasons(table),
    )
}

/// The episodes of one theme across every library, in no order.
pub fn episodes(
    connection: &Connection,
    theme: &str,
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
                    slot: candidate.alone(),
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
        &explain(titles_sql("movies", item::SCORE)),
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
