//! The query of each fact that finds the work it has left. The report counts the same rows, so the
//! operator starts a Job for the work that the Job then finds.
//!
//! Every query binds its parameters by number, as [`params`] makes them: the library as ?1, the
//! time since which an attempt with an answer still counts as ?2, the time since which an error
//! does as ?3, and the times of `spec.refresh` and `spec.retry` as ?4 and ?5. Where the items have
//! a release date, today is ?6. The queries of `marks` and `rating.imdb` have a ?7 and a ?8 of
//! their own.
//!
//! No subquery reads the outer row, so SQLite runs each of them once.

mod art;
mod files;
mod people;
mod titles;

use std::collections::BTreeMap;
use std::sync::OnceLock;
use std::time::{Duration, SystemTime};

use serde::Deserialize;
use sqlite_client::rusqlite::types::Value;

use super::days::{day_of, seconds, time_of};
use super::fact::{FACTS, Fact, result};
use crate::cells;

pub use files::TEXT_SUBTITLES;
pub use titles::{FIGHTS, UNRESOLVED, WAITING};

const DAY: Duration = Duration::from_secs(24 * 60 * 60);
/// How long an answer stands, also the answer that there is nothing: providers gain ids, pictures,
/// and trailers over time.
pub const ANSWER_STANDS: Duration = Duration::from_secs(30 * 24 * 60 * 60);
/// How long an error stands, so a provider that is down is asked again the next day.
pub const ERROR_STANDS: Duration = DAY;

/// The query of a fact, which is built once. Most select the key of the item or the path of the file, and a fact that
/// needs more selects it in the same row.
pub fn query(fact: Fact) -> &'static str {
    static QUERIES: [OnceLock<String>; FACTS.len()] = [const { OnceLock::new() }; FACTS.len()];
    QUERIES[fact as usize].get_or_init(|| built(fact))
}

fn built(fact: Fact) -> String {
    match fact {
        Fact::Probe => files::probe(),
        Fact::Arrival => files::arrival(),
        Fact::Trickplay => files::trickplay(),
        Fact::Appearances => files::appearances(),
        Fact::Titles => files::titles(),
        Fact::Dialogue => files::dialogue(),
        Fact::Marks => files::marks(),
        Fact::Color => files::color(),
        Fact::Identity => titles::identity(),
        Fact::Overview
        | Fact::Tagline
        | Fact::Certification
        | Fact::RatingTmdb
        | Fact::RatingRottenTomatoes
        | Fact::RatingMetacritic => titles::nfo(fact),
        Fact::RatingImdb => titles::rating_imdb(),
        Fact::Credits => titles::credits(),
        Fact::AlternateTitles => titles::alternate_titles(),
        Fact::Keywords => titles::keywords(),
        Fact::Trailer => titles::trailer(),
        Fact::TrailerFile => titles::trailer_file(),
        Fact::Poster
        | Fact::Backdrop
        | Fact::Logo
        | Fact::Clearart
        | Fact::Banner
        | Fact::Landscape
        | Fact::Discart => art::of_a_title(fact),
        Fact::SeasonPoster | Fact::SeasonBanner => art::of_a_season(fact),
        Fact::EpisodeThumb => art::of_an_episode(),
        Fact::ContributorDeaths => people::deaths(),
        Fact::ContributorIds => people::ids(),
        Fact::ContributorBiography => people::file(fact, "biography"),
        Fact::ContributorHeadshot => people::file(fact, "headshot"),
        Fact::ContributorMerge => people::merge(),
        Fact::CreditsMove => people::credits_move(),
    }
}

/// The times of `spec.refresh` and `spec.retry` for one fact. An attempt before the refresh does
/// not count, and one before the retry counts only where it found its answer.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Reopened {
    pub refresh: Option<SystemTime>,
    pub retry: Option<SystemTime>,
}

/// `spec.refresh` and `spec.retry` of a Library, each fact with its time.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ReopenTimes {
    refresh: BTreeMap<String, Stamp>,
    retry: BTreeMap<String, Stamp>,
}

/// A time as the operator writes it.
#[derive(Clone, Copy, Debug, PartialEq, Deserialize)]
#[serde(try_from = "String")]
struct Stamp(SystemTime);

impl TryFrom<String> for Stamp {
    type Error = String;

    fn try_from(text: String) -> Result<Self, String> {
        time_of(&text)
            .map(Self)
            .ok_or_else(|| "not a time in RFC 3339".to_owned())
    }
}

impl ReopenTimes {
    /// Reads the variable that the operator sets. A value that can't be read reopens nothing: as a
    /// refresh it would ask a provider about every title.
    pub fn parse(text: &str) -> Self {
        serde_json::from_str(text).unwrap_or_default()
    }

    pub fn of(&self, fact: Fact) -> Reopened {
        let time = |times: &BTreeMap<String, Stamp>| times.get(fact.name()).map(|stamp| stamp.0);
        Reopened {
            refresh: time(&self.refresh),
            retry: time(&self.retry),
        }
    }
}

/// The parameters of [`query`], with the ones that the report binds for `rating.imdb`.
pub fn params(fact: Fact, library: &str, now: SystemTime, reopened: Reopened) -> Vec<Value> {
    let mut params = cells![
        library.to_owned(),
        seconds(now - ANSWER_STANDS),
        seconds(now - ERROR_STANDS),
        reopened_at(reopened.refresh, now),
        reopened_at(reopened.retry, now),
    ];
    if release_dates(fact).is_some() {
        params.push(day_of(now).into());
    }
    match fact {
        Fact::Marks => params.extend(cells![seconds(now - DAY), seconds(now - 7 * DAY)]),
        Fact::RatingImdb => params.extend(rating_imdb_params(0, true)),
        _ => {}
    }
    params
}

/// The last two parameters of `rating.imdb`: the time of the dataset since which an old attempt
/// still counts, and whether the episodes are in the gap. With a time over 0, a rating with no
/// attempt is a gap too.
pub fn rating_imdb_params(dataset_since: i64, episodes: bool) -> Vec<Value> {
    cells![dataset_since, episodes]
}

/// The tables whose changes can open the gap of one of these facts. The attempts are not one: an
/// attempt only closes a gap, and every attempt that a phase writes would wake it again.
pub fn tables(facts: &[Fact]) -> Vec<&'static str> {
    let mut tables: Vec<&str> = facts
        .iter()
        .flat_map(|fact| {
            let query = query(*fact);
            let words: Vec<&str> = query
                .split([' ', '(', ')'])
                .filter(|word| !word.is_empty())
                .collect();
            words
                .windows(2)
                .filter(|pair| matches!(pair[0], "FROM" | "JOIN"))
                .filter_map(|pair| super::TABLES.iter().find(|table| table.name == pair[1]))
                .map(|table| table.name)
                .collect::<Vec<_>>()
        })
        .filter(|table| *table != "attempts")
        .collect();
    tables.sort_unstable();
    tables.dedup();
    tables
}

/// A time that has not come reopens nothing until then. If it counted now, it would reopen the gap
/// on every run.
fn reopened_at(time: Option<SystemTime>, now: SystemTime) -> i64 {
    time.filter(|time| *time <= now).map_or(0, seconds)
}

/// The end of a query: the item misses what the fact fills, or the fact is asked again, and no
/// attempt still counts.
fn open(fact: Fact, column: &str, missing: &str) -> String {
    format!(
        "({missing} OR {}) AND ({}{})",
        reopened(fact, column),
        not_attempted(fact, column),
        or_released_since(fact, column)
    )
}

/// The results that are tried again after [`ERROR_STANDS`].
fn tried_again() -> String {
    format!("('{}', '{}')", result::ERROR, result::PARTIAL)
}

fn not_attempted(fact: Fact, column: &str) -> String {
    let (name, counts, tried) = (fact.name(), counts_after_retry(""), tried_again());
    format!(
        "{column} NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 \
         AND concern = '{name}' AND at >= ?4 AND {counts} \
         AND ((result NOT IN {tried} AND at >= ?2) OR (result IN {tried} AND at >= ?3)))"
    )
}

/// The items whose attempt is from before the refresh, or found nothing and is from before the
/// retry. They are a gap whatever the fact filled, because what it wrote is still there.
fn reopened(fact: Fact, column: &str) -> String {
    format!(
        "{column} IN (SELECT item FROM attempts WHERE attempts.library = ?1 \
         AND concern = '{}' AND (at < ?4 OR NOT {}))",
        fact.name(),
        counts_after_retry("")
    )
}

/// Whether an attempt counts beside the retry time. The alias is that of the table, with its dot.
fn counts_after_retry(alias: &str) -> String {
    format!("({alias}result = '{}' OR {alias}at >= ?5)", result::FOUND)
}

/// The items that were released after their attempt, and by today: a provider that had nothing
/// before the release can have something now. The dates compare as texts, and a year alone is its
/// first day.
fn or_released_since(fact: Fact, column: &str) -> String {
    let Some(releases) = release_dates(fact) else {
        return String::new();
    };
    format!(
        " OR {column} IN (SELECT a.item FROM attempts AS a \
         JOIN ({releases}) AS r ON r.library = a.library AND r.item = a.item \
         WHERE a.library = ?1 AND a.concern = '{}' \
         AND r.released != '' AND date(a.at, 'unixepoch') < r.released AND ?6 >= r.released)",
        fact.name()
    )
}

/// The library, the item as the attempts name it, and its release date. None for a fact whose items
/// have no date.
fn release_dates(fact: Fact) -> Option<String> {
    match fact {
        Fact::Marks => Some(files::marks_releases()),
        Fact::Identity | Fact::AlternateTitles | Fact::Keywords | Fact::Trailer => {
            Some(titles::releases("id"))
        }
        fact if fact.is_nfo() => Some(titles::releases("id")),
        fact => art::releases(fact),
    }
}

/// The items with a found attempt, as a condition that the item is not one of them.
fn not_found_yet(fact: Fact, column: &str) -> String {
    format!(
        "{column} NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 \
         AND concern = '{}' AND result = '{}')",
        fact.name(),
        result::FOUND
    )
}

#[cfg(test)]
mod tests;
