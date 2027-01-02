//! The search of a title by its name.
//!
//! It is a row of exact tests: the title, the year, the country, the names of the episodes, and the
//! length. A title that is alone after one of them gets the id, and the ledger has the tests that
//! it passed as the reason. Otherwise the titles that are left wait for a person. There is no
//! score, because nobody can check one.

use std::collections::BTreeMap;
use std::time::Duration;

use volume::Ids;
use volume::ledger::Candidate;
use volume::names::Kind;

use super::episodes::{self, Clue};
use super::name::{parts, plain};
use crate::providers::Failed;
use crate::providers::tmdb::{self, Tmdb};

/// How far the provider's length can be from that of the file.
const MARGIN: Duration = Duration::from_secs(5 * 60);

/// What is known of the title.
pub(super) struct Search {
    pub kind: Kind,
    pub title: String,
    /// 0 for none.
    pub year: i64,
    /// Zero for an unknown one.
    pub length: Duration,
    pub episodes: Vec<Clue>,
}

#[derive(Debug, PartialEq)]
pub(super) enum Found {
    One {
        id: i64,
        reason: String,
    },
    /// Nobody, or several that a person has to choose from.
    Several(Vec<Candidate>),
}

/// One title of TMDb with the same name, with its length once that was asked.
struct Match {
    title: tmdb::Found,
    length: Duration,
}

pub(super) fn climb(tmdb: &Tmdb, search: Search) -> Result<Found, Failed> {
    let (search, country) = without_qualifier(search);
    let mut tests = vec!["title"];
    let mut matches = with_the_year(tmdb, &search, search.year)?;
    if search.year > 0 {
        // TMDb has the first release anywhere, which can be a year from the one in a name.
        let near = matches.is_empty();
        tests.push(if near {
            "a year on either side"
        } else {
            "year"
        });
        if near {
            matches = with_the_year(tmdb, &search, search.year - 1)?;
            for other in with_the_year(tmdb, &search, search.year + 1)? {
                if !matches.iter().any(|held| held.title.id == other.title.id) {
                    matches.push(other);
                }
            }
        }
    }
    // A country that no title has is no reason for an empty answer. The person sees it.
    if matches.iter().any(|held| is_from(held, &country)) {
        matches.retain(|held| is_from(held, &country));
        tests.push("country");
    }
    if matches.len() > 1 {
        let mut kept = Vec::new();
        for (place, held) in matches.iter().enumerate() {
            if episodes::are_of(tmdb, search.kind, held.title.id, &search.episodes)? {
                kept.push(place);
            }
        }
        if let [place] = kept[..] {
            tests.push("episode names");
            return Ok(one(&matches[place], &tests));
        }
        if !search.length.is_zero() {
            for held in &mut matches {
                held.length = tmdb.runtime(search.kind, held.title.id)?;
            }
            let near = |held: &&Match| {
                !held.length.is_zero() && held.length.abs_diff(search.length) <= MARGIN
            };
            let near: Vec<&Match> = matches.iter().filter(near).collect();
            if let [held] = near[..] {
                tests.push("runtime");
                return Ok(one(held, &tests));
            }
        }
    }
    Ok(match &matches[..] {
        [held] => one(held, &tests),
        _ => Found::Several(
            matches
                .iter()
                .map(|held| candidate(held, &search))
                .collect(),
        ),
    })
}

fn one(held: &Match, tests: &[&str]) -> Found {
    let reason = match tests {
        [first @ .., last] if first.len() > 1 => format!("{}, and {last}", first.join(", ")),
        _ => tests.join(" and "),
    };
    Found::One {
        id: held.title.id,
        reason,
    }
}

/// Takes the year or the country from the end of a title, such as `Harbor Lights (US)`. The
/// provider has neither in its title. A country is a test only for a series, because TMDb says it
/// for those.
fn without_qualifier(mut search: Search) -> (Search, String) {
    let (title, qualifier) = parts(&search.title);
    let (title, qualifier) = (title.to_owned(), qualifier.to_owned());
    search.title = title;
    let year = if qualifier.len() == 4 {
        nfo::leading_year(&qualifier)
    } else {
        0
    };
    if year > 0 {
        if search.year == 0 {
            search.year = year;
        }
        return (search, String::new());
    }
    let is_country =
        qualifier.len() == 2 && qualifier.bytes().all(|letter| letter.is_ascii_alphabetic());
    if search.kind != Kind::Series || !is_country {
        return (search, String::new());
    }
    (search, qualifier.to_ascii_uppercase())
}

fn is_from(held: &Match, country: &str) -> bool {
    held.title
        .origin_country
        .iter()
        .any(|origin| origin == country)
}

/// The titles with the same name, as the provider writes it or as it was at the first release, from
/// a year above 0.
fn with_the_year(tmdb: &Tmdb, search: &Search, year: i64) -> Result<Vec<Match>, Failed> {
    let wanted = plain(&search.title);
    let found = tmdb.search(search.kind, &search.title, year)?;
    let same = |title: &tmdb::Found| {
        (plain(title.name()) == wanted || plain(title.original_name()) == wanted)
            && (year <= 0 || title.year() == year)
    };
    let held = |title| Match {
        title,
        length: Duration::ZERO,
    };
    Ok(found.into_iter().filter(same).map(held).collect())
}

/// One title for a person to choose, with what matched, so that they don't have to search again.
fn candidate(held: &Match, search: &Search) -> Candidate {
    let year = match search.year {
        0 => "the name carries no year",
        year if year == held.title.year() => "match",
        _ => "no match",
    };
    let mut receipt = BTreeMap::from([
        ("title".to_owned(), "match".to_owned()),
        ("year".to_owned(), year.to_owned()),
    ]);
    if !search.length.is_zero() && !held.length.is_zero() {
        let minutes =
            (held.length.abs_diff(search.length) + Duration::from_secs(30)).as_secs() / 60;
        let off = if minutes == 0 {
            "match".to_owned()
        } else {
            format!("{minutes} minutes off")
        };
        receipt.insert("runtime".to_owned(), off);
    }
    Candidate {
        id: Ids::from([("tmdb", held.title.id.to_string().as_str())]),
        title: held.title.name().to_owned(),
        year: held.title.year(),
        receipt,
    }
}

#[cfg(test)]
mod tests;
