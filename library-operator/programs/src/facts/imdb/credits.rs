//! The credits of the titles of the gap.
//!
//! `title.principals` names a person only by their id at IMDb, and the names are in `name.basics`,
//! which is the larger read. An entry in `.contributors/` has the name too, so `name.basics` is not
//! read when everybody has one.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use volume::Ids;

use super::{Rows, ids_at_imdb, took};
use crate::catalog::fact::Fact;
use crate::facts::Work;
use crate::facts::contributors::store;
use crate::providers::credited::{CreditedActor, CreditedPerson, TitleCredits};
use crate::providers::imdb::{Datasets, NAME_BASICS, Row, TITLE_PRINCIPALS};

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
enum Part {
    Actor,
    Director,
    Writer,
}

/// The categories of IMDb that are a part. The others, such as the producers and the footage from
/// an archive, have no place in the credits of a title.
fn part_of(category: &[u8]) -> Option<Part> {
    match category {
        b"actor" | b"actress" | b"self" => Some(Part::Actor),
        b"director" => Some(Part::Director),
        b"writer" => Some(Part::Writer),
        _ => None,
    }
}

/// One row of `title.principals`.
struct Principal {
    ordering: i64,
    person: String,
    part: Part,
    /// The roles, as a list in JSON.
    characters: String,
}

fn principal_in(row: Row<'_>) -> Option<Principal> {
    Some(Principal {
        part: part_of(row.cell(3))?,
        ordering: row.text(1).parse().unwrap_or(0),
        person: row.text(2).into_owned(),
        characters: row.text(5).into_owned(),
    })
}

#[derive(Default)]
pub struct Credits {
    /// The id at IMDb of each title, and an empty one where nobody knows it. A title without one is
    /// covered too.
    titles: HashMap<String, String>,
    /// By the id at IMDb.
    credits: HashMap<String, TitleCredits>,
}

impl Credits {
    pub fn of_a_title(&self, imdb: &str) -> Option<TitleCredits> {
        self.credits.get(imdb).cloned()
    }
}

/// The names of people by their id, from their entries and then from `name.basics`.
fn names_of(
    work: &Arc<Work>,
    datasets: &Datasets,
    people: HashSet<&str>,
) -> Result<HashMap<String, String>, String> {
    let (mut names, mut unnamed) = (HashMap::new(), HashSet::new());
    for person in people {
        match store::name_of(work, "imdb", person).filter(|name| !name.is_empty()) {
            Some(name) => drop(names.insert(person.to_owned(), name)),
            None => drop(unnamed.insert(person.as_bytes())),
        }
    }
    if unnamed.is_empty() {
        return Ok(names);
    }
    let began = work.clock.running();
    datasets.read(NAME_BASICS, &mut |row| {
        if unnamed.contains(row.cell(0)) {
            names.insert(row.text(0).into_owned(), row.text(1).trim().to_owned());
        }
    })?;
    work.say(&format!(
        "read {NAME_BASICS} in {} for the names of {} people",
        took(work, began),
        unnamed.len()
    ));
    Ok(names)
}

/// One title's credits in IMDb's order, each person once in each part. A person without a name is
/// left out.
fn credits_of(mut rows: Vec<Principal>, names: &HashMap<String, String>) -> TitleCredits {
    rows.sort_by_key(|row| row.ordering);
    let (mut credits, mut held) = (TitleCredits::default(), HashSet::new());
    for row in &rows {
        let Some(name) = names.get(&row.person).filter(|name| !name.is_empty()) else {
            continue;
        };
        if !held.insert((row.part, &row.person)) {
            continue;
        }
        let person = CreditedPerson {
            name: name.clone(),
            ids: Ids::from([("imdb", row.person.as_str())]),
        };
        match row.part {
            Part::Director => credits.directors.push(person),
            Part::Writer => credits.writers.push(person),
            Part::Actor => credits.cast.push(CreditedActor {
                name: person.name,
                role: role_of(&row.characters),
                order: i64::try_from(credits.cast.len()).unwrap_or(i64::MAX),
                thumb: String::new(),
                ids: person.ids,
            }),
        }
    }
    credits
}

/// An actor can play several characters. Jellyfin writes them with a slash between them too.
fn role_of(characters: &str) -> String {
    let characters: Vec<Option<String>> = serde_json::from_str(characters).unwrap_or_default();
    let named = characters
        .into_iter()
        .flatten()
        .filter(|one| !one.trim().is_empty());
    named.collect::<Vec<_>>().join(" / ")
}

impl Rows for Credits {
    const FACT: Fact = Fact::Credits;
    const LEAVES: &'static str = "credits gap to the other sources";

    fn wanted(work: &Work, ids: &[String]) -> Result<Self, String> {
        let at_imdb = ids_at_imdb(work)?;
        let titles = ids
            .iter()
            .map(|id| (id.clone(), at_imdb.get(id).cloned().unwrap_or_default()));
        Ok(Self {
            titles: titles.collect(),
            ..Self::default()
        })
    }

    fn is_empty(&self) -> bool {
        self.titles.is_empty()
    }

    fn covers(&self, id: &str) -> bool {
        self.titles.contains_key(id)
    }

    fn read(&mut self, work: &Arc<Work>, datasets: &Datasets) -> Result<(), String> {
        let wanted: HashSet<&[u8]> = self
            .titles
            .values()
            .filter(|id| !id.is_empty())
            .map(String::as_bytes)
            .collect();
        if wanted.is_empty() {
            return Ok(());
        }
        let began = work.clock.running();
        let mut titles: HashMap<String, Vec<Principal>> = HashMap::new();
        datasets.read(TITLE_PRINCIPALS, &mut |row| {
            if wanted.contains(row.cell(0))
                && let Some(principal) = principal_in(row)
            {
                titles
                    .entry(row.text(0).into_owned())
                    .or_default()
                    .push(principal);
            }
        })?;
        work.say(&format!(
            "read {TITLE_PRINCIPALS} in {} and kept the credits of {} of the {} titles the gap asks for",
            took(work, began),
            titles.len(),
            wanted.len()
        ));
        let people = titles
            .values()
            .flatten()
            .map(|row| row.person.as_str())
            .collect();
        let names = names_of(work, datasets, people)?;
        self.credits = titles
            .into_iter()
            .map(|(title, rows)| (title, credits_of(rows, &names)))
            .collect();
        Ok(())
    }

    fn add(&mut self, other: Self) {
        self.titles.extend(other.titles);
        self.credits.extend(other.credits);
    }
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::providers::imdb::rows_of_a_text;

    #[derive(Deserialize)]
    struct Recorded {
        rows: String,
        names: HashMap<String, String>,
        cast: Option<Vec<Person>>,
        directors: Option<Vec<Person>>,
        writers: Option<Vec<Person>>,
    }

    #[derive(Debug, Deserialize, PartialEq)]
    struct Person {
        name: String,
        #[serde(default)]
        role: String,
        imdb: String,
    }

    fn person(name: &str, role: &str, ids: &Ids) -> Person {
        Person {
            name: name.to_owned(),
            role: role.to_owned(),
            imdb: ids["imdb"].clone(),
        }
    }

    #[test]
    fn the_credits_are_those_that_were_recorded() {
        let recorded: Vec<Recorded> =
            serde_json::from_str(include_str!("../../../testdata/imdb/principals.json")).unwrap();
        for one in recorded {
            let mut rows = Vec::new();
            rows_of_a_text(&one.rows, &mut |row| {
                if row.cell(0) == b"tt1" {
                    rows.extend(principal_in(row));
                }
            });
            let credits = credits_of(rows, &one.names);
            let cast: Vec<Person> = credits
                .cast
                .iter()
                .map(|one| person(&one.name, &one.role, &one.ids))
                .collect();
            let crew = |people: &[CreditedPerson]| -> Vec<Person> {
                people
                    .iter()
                    .map(|one| person(&one.name, "", &one.ids))
                    .collect()
            };
            assert_eq!(cast, one.cast.unwrap_or_default(), "{}", one.rows);
            assert_eq!(
                crew(&credits.directors),
                one.directors.unwrap_or_default(),
                "{}",
                one.rows
            );
            assert_eq!(
                crew(&credits.writers),
                one.writers.unwrap_or_default(),
                "{}",
                one.rows
            );
            assert!(
                credits
                    .cast
                    .iter()
                    .zip(0..)
                    .all(|(actor, order)| actor.order == order)
            );
        }
    }
}
