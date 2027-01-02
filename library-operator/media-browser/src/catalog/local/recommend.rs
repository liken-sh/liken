// The reads of what people recommended to each other. The progress store
// names a work by its aliases, so each read joins it to the catalog the way
// the plays do, and a title that left the catalog has nothing to join and is
// in no answer. The rules of who sees what are in `catalog/recommend.rs`.

use std::collections::{BTreeMap, BTreeSet, HashSet};

use rusqlite::{Connection, OptionalExtension, ToSql};

use super::{collect, item};
use crate::catalog::recommend::{Act, Press, Told, gave, given, recommenders, shared};
use crate::catalog::{Pair, Recommendations, Room, Slot, Touched, Work};

// The tables of the store that these reads take. A screen can start before
// the progress agent has loaded the schema that has them, and a statement
// that names a missing table fails and drops the connection, so each read
// asks first.
const TABLES: &str = "SELECT COUNT(*) = 3 FROM progress.sqlite_master \
                      WHERE type = 'table' AND name IN \
                      ('recommendations', 'recommendation_aliases', 'recommendation_people')";

fn stored(connection: &Connection) -> rusqlite::Result<bool> {
    connection.query_row(TABLES, [], |row| row.get(0))
}

// The bound parameters of a list of names, from `?{first}` on, so no name
// reaches the SQL text.
fn parameters(first: usize, names: &[String]) -> String {
    let names: Vec<String> = (first..first + names.len())
        .map(|at| format!("?{at}"))
        .collect();
    names.join(", ")
}

/// One work that was recommended to somebody at the screen, with every pair
/// that says so.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Offered {
    /// The item table of the work, `movies` or `series`.
    pub table: &'static str,
    pub work: Work,
    pub told: Vec<Told>,
}

fn offered_sql(here: &[String]) -> String {
    format!(
        "SELECT DISTINCT press.kind, named.library, named.item, \
                pair.recommender, pair.recipient, press.at \
         FROM progress.recommendation_people pair \
         JOIN progress.recommendations press ON press.recommendation = pair.recommendation \
         JOIN progress.recommendation_aliases id ON id.recommendation = pair.recommendation \
         JOIN aliases named ON named.alias = press.kind || ':' || id.provider || ':' || id.id \
         WHERE pair.recipient IN ({}) AND pair.withdrawn = 0 \
           AND pair.recommender <> pair.recipient \
         ORDER BY named.library, named.item",
        parameters(1, here)
    )
}

/// Every work this room shares, the newest recommendation first, before the
/// question of who watched it. A pair from a person the browser does not
/// know counts for nobody.
pub fn offered(connection: &Connection, room: &Room) -> rusqlite::Result<Vec<Offered>> {
    if room.here.is_empty() || !stored(connection)? {
        return Ok(Vec::new());
    }
    let rows = collect(
        connection,
        &offered_sql(&room.here),
        &bound(&room.here),
        |row| {
            let kind: String = row.get(0)?;
            let work: Work = (row.get(1)?, row.get(2)?);
            let told = Told {
                recommender: row.get(3)?,
                recipient: row.get(4)?,
                at: row.get(5)?,
            };
            Ok((kind, work, told))
        },
    )?;
    let mut works: BTreeMap<(&'static str, Work), Vec<Told>> = BTreeMap::new();
    for (kind, work, told) in rows {
        let table = match kind.as_str() {
            "movie" => "movies",
            "series" => "series",
            _ => continue,
        };
        if room.knows(&told.recommender) {
            works.entry((table, work)).or_default().push(told);
        }
    }
    let mut offered: Vec<Offered> = works
        .into_iter()
        .filter(|(_, told)| shared(room, told))
        .map(|((table, work), told)| Offered { table, work, told })
        .collect();
    // The sort is stable, so two works of one second stay in the order of
    // their libraries and ids.
    offered.sort_by_key(|offer| -newest(&offer.told));
    Ok(offered)
}

fn newest(told: &[Told]) -> i64 {
    told.iter().map(|pair| pair.at).max().unwrap_or(0)
}

/// The slots of these works, in their order, each with its recommenders. A
/// work that two libraries hold under one id is one slot, from the first of
/// them, as in the lists of the day.
pub fn slots(connection: &Connection, offered: &[Offered]) -> rusqlite::Result<Vec<Slot>> {
    let mut slots = Vec::new();
    let mut drawn = HashSet::new();
    for offer in offered {
        let (library, id) = &offer.work;
        if drawn.contains(id) {
            continue;
        }
        let sql = format!(
            "SELECT {columns}, {seasons} FROM {table} WHERE library = ?1 AND id = ?2",
            columns = item::COLUMNS,
            seasons = item::seasons(offer.table),
            table = offer.table,
        );
        let slot = connection
            .prepare_cached(&sql)?
            .query_row([library, id], |row| {
                Ok(Slot {
                    seasons: row.get(item::WIDTH)?,
                    recommenders: recommenders(&offer.told, false),
                    ..Slot::of(library, offer.table, item::title(row)?)
                })
            })
            .optional()?;
        if let Some(slot) = slot {
            drawn.insert(id);
            slots.push(slot);
        }
    }
    Ok(slots)
}

/// What the store says on one title's page: who recommended it to somebody
/// at the screen, and whom they recommended it to.
pub fn page(
    connection: &Connection,
    library: &str,
    id: &str,
    room: &Room,
) -> rusqlite::Result<Recommendations> {
    if room.here.is_empty() || !stored(connection)? {
        return Ok(Recommendations::default());
    }
    let here = parameters(3, &room.here);
    let sql = format!(
        "SELECT pair.recommendation, pair.recommender, pair.recipient, press.at \
         FROM progress.recommendation_people pair \
         JOIN progress.recommendations press ON press.recommendation = pair.recommendation \
         WHERE (pair.recipient IN ({here}) OR pair.recommender IN ({here})) \
           AND pair.withdrawn = 0 AND pair.recommender <> pair.recipient \
           AND EXISTS (SELECT 1 FROM progress.recommendation_aliases id \
                       JOIN aliases named ON named.library = ?1 \
                         AND named.alias = press.kind || ':' || id.provider || ':' || id.id \
                       WHERE id.recommendation = pair.recommendation AND named.item = ?2)"
    );
    let mut params: Vec<&dyn ToSql> = vec![&library, &id];
    params.extend(bound(&room.here));
    let rows = collect(connection, &sql, &params, |row| {
        let pair = Pair {
            recommendation: row.get(0)?,
            recommender: row.get(1)?,
            recipient: row.get(2)?,
        };
        Ok((pair, row.get::<_, i64>(3)?))
    })?;
    let told: Vec<Told> = rows
        .iter()
        .filter(|(pair, _)| room.has(&pair.recipient) && room.knows(&pair.recommender))
        .map(|(pair, at)| Told {
            recommender: pair.recommender.clone(),
            recipient: pair.recipient.clone(),
            at: *at,
        })
        .collect();
    Ok(Recommendations {
        by: recommenders(&told, true),
        to: given(
            rows.into_iter()
                .map(|(pair, _)| pair)
                .filter(|pair| gave(room, pair)),
        ),
    })
}

/// Whether the store has this press. A withdraw is there when each of its
/// rows is withdrawn, and also when a row is gone from a press that is
/// recorded, because a person it names was forgotten.
pub fn recorded(connection: &Connection, press: &Press) -> rusqlite::Result<bool> {
    if !stored(connection)? {
        return Ok(false);
    }
    let mut parent = connection.prepare_cached(
        "SELECT EXISTS (SELECT 1 FROM progress.recommendations WHERE recommendation = ?1)",
    )?;
    let Act::Withdraw { rows } = &press.message.act else {
        return parent.query_row([&press.name], |row| row.get(0));
    };
    let mut pair = connection.prepare_cached(
        "SELECT withdrawn FROM progress.recommendation_people \
         WHERE recommendation = ?1 AND recommender = ?2 AND recipient = ?3",
    )?;
    for row in rows {
        let withdrawn: Option<i64> = pair
            .query_row(
                [&row.recommendation, &row.recommender, &row.recipient],
                |row| row.get(0),
            )
            .optional()?;
        let done = match withdrawn {
            Some(at) => at > 0,
            None => parent.query_row([&row.recommendation], |row| row.get(0))?,
        };
        if !done {
            return Ok(false);
        }
    }
    Ok(true)
}

const WORKS: &str = "SELECT DISTINCT named.library, named.item \
                     FROM progress.recommendations press \
                     JOIN progress.recommendation_aliases id ON id.recommendation = press.recommendation \
                     JOIN aliases named ON named.alias = press.kind || ':' || id.provider || ':' || id.id \
                     WHERE press.recommendation = ?1 ORDER BY 1, 2";

const PEOPLE: &str = "SELECT recommender, recipient FROM progress.recommendation_people \
                      WHERE recommendation = ?1";

/// Resolve each press that the store named to its works and its people.
/// `presses` maps each press to the people of the rows that changed, which
/// a delete took out of the store. A press whose work the catalog does not
/// have is in the answer with no work, because the browser may still hold
/// that press.
pub fn resolve(
    connection: &Connection,
    presses: &BTreeMap<String, BTreeSet<String>>,
) -> rusqlite::Result<Vec<Touched>> {
    let mut works = connection.prepare_cached(WORKS)?;
    let mut people = connection.prepare_cached(PEOPLE)?;
    let mut touched = Vec::new();
    for (press, changed) in presses {
        let mut named = changed.clone();
        for pair in people.query_map([press], |row| Ok([row.get(0)?, row.get(1)?]))? {
            named.extend(pair?);
        }
        touched.push(Touched {
            works: works
                .query_map([press], |row| Ok((row.get(0)?, row.get(1)?)))?
                .collect::<rusqlite::Result<_>>()?,
            people: named.into_iter().collect(),
        });
    }
    Ok(touched)
}

fn bound(names: &[String]) -> Vec<&dyn ToSql> {
    names.iter().map(|name| name as &dyn ToSql).collect()
}

/// The lines of SQLite's plan for the strip's read, so a test checks how it
/// finds its rows.
#[cfg(test)]
pub fn plan(connection: &Connection, here: &[String]) -> rusqlite::Result<Vec<String>> {
    let sql = format!("EXPLAIN QUERY PLAN {}", offered_sql(here));
    collect(connection, &sql, &bound(here), |row| row.get(3))
}
