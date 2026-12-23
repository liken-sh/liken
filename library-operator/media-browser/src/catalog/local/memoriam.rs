// The reads behind the strips for the people who died lately. One scan of
// the contributors finds the deaths of the last weeks, which are a few people
// of tens of thousands, and the credits index finds each one's work.

use std::collections::{HashMap, HashSet};

use rusqlite::Connection;

use super::{collect, people};
use crate::catalog::draw::Date;
use crate::catalog::memoriam::{self, Mourned};
use crate::catalog::{Slot, birthday};

// Whether the contributors table has the day each death was found. An agent
// that has not restarted with the schema that adds the column has none, and
// each person is then shown from the date of death alone.
fn has_found(connection: &Connection) -> rusqlite::Result<bool> {
    let sql = "SELECT COUNT(*) FROM pragma_table_info('contributors') WHERE name = 'died_found'";
    connection.query_row(sql, [], |row| Ok(row.get::<_, i64>(0)? > 0))
}

/// Everybody who is shown today, each person once, whichever libraries hold
/// them.
pub fn shown(
    connection: &Connection,
    today: Date,
    kinds: &HashMap<String, String>,
) -> rusqlite::Result<Vec<Mourned>> {
    let found = match has_found(connection)? {
        true => "died_found",
        false => "''",
    };
    let sql = format!(
        "SELECT library, path, name, born, died, {found} FROM contributors \
         WHERE died >= ?1 AND died <= ?2 ORDER BY library, path"
    );
    let first = memoriam::since(today).iso();
    let rows = collect(connection, &sql, &[&first, &today.iso()], |row| {
        let died: String = row.get(4)?;
        let until = memoriam::until(&died, &row.get::<_, String>(5)?);
        Ok((
            until.is_some_and(|last| today.seconds() <= last),
            Mourned {
                entries: vec![(row.get(0)?, row.get(1)?)],
                name: row.get(2)?,
                born: row.get(3)?,
                died,
                ..Mourned::default()
            },
        ))
    })?;

    let mut held: HashSet<(String, String)> = HashSet::new();
    let mut shown = Vec::new();
    for (current, mut person) in rows {
        let (library, path) = person.entries[0].clone();
        if !current || held.contains(&person.entries[0]) {
            continue;
        }
        person.entries = people::entries(connection, &library, &path)?;
        held.extend(person.entries.iter().cloned());
        (person.led, person.small) = titles(connection, &person.entries, kinds)?;
        shown.push(person);
    }
    Ok(shown)
}

/// The titles a person led, by the rule a birthday counts them by, and the
/// titles they had a smaller part in. Each title is in one list and in it
/// once, whichever libraries hold it, newest first. A title they only wrote is
/// in neither.
pub fn titles(
    connection: &Connection,
    entries: &[(String, String)],
    kinds: &HashMap<String, String>,
) -> rusqlite::Result<(Vec<Slot>, Vec<Slot>)> {
    let sql = "SELECT item, MAX(part = 'director' OR billing < ?3) FROM credits \
               WHERE library = ?1 AND contributor = ?2 AND part IN ('director', 'actor') \
               GROUP BY item";
    let mut parts: HashMap<String, bool> = HashMap::new();
    for (library, path) in entries {
        let credited = collect(
            connection,
            sql,
            &[library, path, &birthday::BILLED],
            |row| Ok((row.get::<_, String>(0)?, row.get::<_, bool>(1)?)),
        )?;
        for (item, leads) in credited {
            *parts.entry(item).or_default() |= leads;
        }
    }
    let (mut led, mut small) = (Vec::new(), Vec::new());
    for work in people::works(connection, entries, kinds)? {
        // The first library's copy takes the title out, and a second copy
        // then finds none.
        match parts.remove(&work.id) {
            Some(true) => led.push(work),
            Some(false) => small.push(work),
            None => {}
        }
    }
    Ok((led, small))
}
