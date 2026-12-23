// The three grouped reads behind the pool, each over an index the
// catalog already holds: `genres` by `(library, genre)`, `credits` by
// `(library, contributor, item)`, and `movies` by `(library, set_id)`. The
// lists of the day join them in `catalog/pool.rs`.

use rusqlite::Connection;

use super::collect;
use crate::catalog::birthday;
use crate::catalog::draw::Date;
use crate::catalog::pool::Candidate;
use crate::catalog::recency::{FLOOR, WORKS_FLOOR};
use crate::catalog::{GenreSort, Order, Query};

/// Every candidate: the genres, then the people, then the sets, each
/// with its weight. The order of the answer is fixed by name, so the draw
/// sees the same pool on every read.
pub fn candidates(connection: &Connection, today: Date) -> rusqlite::Result<Vec<Candidate>> {
    let mut pool = genres(connection)?;
    pool.extend(people(connection, today)?);
    pool.extend(sets(connection)?);
    Ok(pool)
}

// Every genre with enough titles for a strip, weighed by the titles that
// carry it, and a title that leads with it counts twice, so a genre that
// leads is weightier than one that trails.
fn genres(connection: &Connection) -> rusqlite::Result<Vec<Candidate>> {
    let sql = "SELECT genre, COUNT(*) + SUM(rank = 0) FROM genres \
               WHERE genre != '' GROUP BY genre \
               HAVING COUNT(*) >= ?1 ORDER BY genre";
    collect(connection, sql, &[&(FLOOR as i64)], |row| {
        let name: String = row.get(0)?;
        Ok(Candidate {
            query: Query::Genre {
                name: name.clone(),
                order: Order::Released,
                sort: GenreSort::default(),
            },
            name,
            weight: weight(row.get(1)?),
        })
    })
}

// Every person with an entry and more than `WORKS_FLOOR` distinct
// titles credited in one library, weighed by that count. A person's
// works read joins their entries across libraries; the pool counts one
// library's entry, so this read stays one group over the credits
// index.
// Where today is the birthday of somebody who leads enough works, the
// pool holds those people and no others, so the day's person is one of
// them.
fn people(connection: &Connection, today: Date) -> rusqlite::Result<Vec<Candidate>> {
    let sql = "SELECT credited.library, credited.contributor, contributors.name, credited.works, \
                      contributors.born \
               FROM (\
                 SELECT library, contributor, COUNT(DISTINCT item) AS works \
                 FROM credits WHERE contributor != '' \
                 GROUP BY library, contributor HAVING works > ?1\
               ) AS credited \
               JOIN contributors ON contributors.library = credited.library \
               AND contributors.path = credited.contributor \
               ORDER BY contributors.name, credited.library";
    let people: Vec<(Candidate, String)> =
        collect(connection, sql, &[&(WORKS_FLOOR as i64)], |row| {
            Ok((
                Candidate {
                    query: Query::Person {
                        library: row.get(0)?,
                        path: row.get(1)?,
                    },
                    name: row.get(2)?,
                    weight: weight(row.get(3)?),
                },
                row.get(4)?,
            ))
        })?;
    let mut born_today = Vec::new();
    for (person, born) in &people {
        if birthday::years(born, today).is_none() {
            continue;
        }
        let leads = leads(connection, &person.query)?;
        if leads >= birthday::LEADS {
            born_today.push(Candidate {
                weight: weight(leads),
                ..person.clone()
            });
        }
    }
    if born_today.is_empty() {
        return Ok(people.into_iter().map(|(person, _)| person).collect());
    }
    // They weigh together what everybody would have, so the strip stands
    // where a person's strip does on any other day.
    let everybody: u64 = people.iter().map(|(person, _)| person.weight).sum();
    let theirs: u64 = born_today.iter().map(|person| person.weight).sum();
    for person in &mut born_today {
        person.weight = (person.weight * everybody / theirs).max(1);
    }
    Ok(born_today)
}

// How many works a person directs, or is billed near the top of.
fn leads(connection: &Connection, person: &Query) -> rusqlite::Result<i64> {
    let Query::Person { library, path } = person else {
        return Ok(0);
    };
    let sql = "SELECT COUNT(DISTINCT item) FROM credits \
               WHERE library = ?1 AND contributor = ?2 \
               AND (part = 'director' OR (part = 'actor' AND billing < ?3))";
    connection.query_row(sql, (library, path, birthday::BILLED), |row| row.get(0))
}

// Every set with enough members for a strip, weighed by its member count.
// A set of three once took the day's place and then drew nothing.
fn sets(connection: &Connection) -> rusqlite::Result<Vec<Candidate>> {
    let sql = "SELECT sets.library, sets.id, sets.title, COUNT(*) AS members \
               FROM sets JOIN movies ON movies.library = sets.library \
               AND movies.set_id = sets.id \
               GROUP BY sets.library, sets.id \
               HAVING members >= ?1 \
               ORDER BY sets.title, sets.library, sets.id";
    collect(connection, sql, &[&(FLOOR as i64)], |row| {
        Ok(Candidate {
            query: Query::Set {
                library: row.get(0)?,
                id: row.get(1)?,
            },
            name: row.get(2)?,
            weight: weight(row.get(3)?),
        })
    })
}

fn weight(count: i64) -> u64 {
    count.max(0) as u64
}
