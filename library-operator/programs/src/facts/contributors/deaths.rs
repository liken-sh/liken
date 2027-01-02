//! The fact `contributor.deaths`: who died lately.
//!
//! The fact about the ids reads the date of a death once. So once a day this fact asks Wikidata for
//! everybody who died in the last 30 days, and looks for the people of the library in the answer.
//! The request has two dates, and nothing about the library.
//!
//! Anybody can edit Wikidata, so its date is never written into an entry. A person on the list
//! becomes a gap of their ids, and TMDb decides. People whose known death is recent are on the list
//! too, so a date that TMDb takes back goes.

use std::collections::BTreeMap;
use std::path::Path;
use std::sync::Arc;
use std::time::{Duration, SystemTime};

use sqlite_client::rusqlite::params_from_iter;
use volume::ledger::{Attempt, Death, Ledger, Names};
use volume::{Contributor, Time, read_contributor, read_ledger};

use super::Work;
use super::ids::{Answer, edited};
use super::store::{FILE, SCHEMES, STORE};
use crate::catalog::days::{day_of, seconds};
use crate::catalog::fact::{Fact, result};
use crate::catalog::gaps::ERROR_STANDS;
use crate::catalog::table::Statement;
use crate::catalog::titles::{ATTEMPTS, AttemptRow};
use crate::cells;
use crate::facts::work::SELF;
use crate::providers::wikidata::{self, Dead, Wikidata};

const FACT: Fact = Fact::ContributorDeaths;

/// The days of one list, which is also how long TMDb is asked each day about a person of whose
/// death it has no date.
const WINDOW: Duration = Duration::from_secs(30 * 24 * 60 * 60);

/// The most ids of one query.
const BATCH: usize = 200;

pub(super) fn run(work: &Arc<Work>) -> Result<(), String> {
    let now = work.clock.now();
    if work.gap(FACT)?.is_empty() {
        return Ok(());
    }
    let store = work.root.join(STORE);
    let ledger = match read_ledger(&store, FACT.name()) {
        Ok(ledger) => ledger,
        Err(error) => {
            work.say(&format!(
                "could not read the ledger of recent deaths, so this run asks nothing: {error}"
            ));
            return Ok(());
        }
    };
    // The catalog's row is a copy of the ledger. It is behind in a catalog that is new, and where
    // another cluster on the same volume asked.
    if !still_stands(work, &ledger, now) {
        ask(work, &store, &ledger, now)?;
    }
    write_rows(work)
}

/// Whether the last list still counts, by the rule of the gap.
fn still_stands(work: &Work, ledger: &Ledger, now: SystemTime) -> bool {
    let Some(asked) = ledger.attempt_at(SELF) else {
        return false;
    };
    let reopened = work.reopened(FACT);
    let since = |time: Option<SystemTime>| time.filter(|time| *time <= now).map_or(0, seconds);
    let at = asked.at.unix();
    seconds(now) - at <= seconds(SystemTime::UNIX_EPOCH + ERROR_STANDS)
        && at >= since(reopened.refresh)
        && (asked.result == result::FOUND || at >= since(reopened.retry))
}

/// Makes a new list. The ledger has the time first, as an error: a volume that takes no write then
/// costs no request, and a run that stops here asks again tomorrow. The people of the last list
/// stay until there is an answer.
fn ask(work: &Work, store: &Path, ledger: &Ledger, now: SystemTime) -> Result<(), String> {
    let since = first_day(now);
    let kept = ledger
        .deaths
        .iter()
        .filter(|death| death.died >= since)
        .cloned()
        .collect();
    if let Err(error) = note(
        work,
        store,
        now,
        result::ERROR,
        &that_can_be_written(work, kept),
    ) {
        work.say(&format!(
            "could not record an ask for recent deaths, so this run asks nothing: {error}"
        ));
        return Ok(());
    }
    let wikidata = Wikidata::new(&work.access, &wikidata::BLOCK.account());
    let tomorrow = day_of(now + Duration::from_secs(24 * 60 * 60));
    let dead = match wikidata.dead(&since, &tomorrow) {
        Ok(dead) => dead,
        Err(error) => {
            work.count(FACT, result::ERROR);
            work.say(&format!(
                "could not ask Wikidata who died since {since}: {error}"
            ));
            return Ok(());
        }
    };
    let mut listed = known(work, &since, &day_of(now))
        .map_err(|error| format!("reading the recent deaths of {}: {error}", work.library))?;
    listed
        .extend(of_the_library(work, &dead).map_err(|error| {
            format!("finding the people of {} who died: {error}", work.library)
        })?);
    let listed = listed
        .into_iter()
        .map(|(contributor, died)| Death { contributor, died })
        .collect();
    let listed = that_can_be_written(work, listed);
    let result = if listed.is_empty() {
        result::NOTHING
    } else {
        result::FOUND
    };
    if let Err(error) = note(work, store, now, result, &listed) {
        work.say(&format!("could not record who died since {since}: {error}"));
        return Ok(());
    }
    work.count(FACT, result);
    work.say(&format!(
        "asked Wikidata who died since {since}: the list of people to read again has {}",
        listed.len()
    ));
    Ok(())
}

fn first_day(now: SystemTime) -> String {
    day_of(now - WINDOW)
}

fn note(
    work: &Work,
    store: &Path,
    now: SystemTime,
    result: &str,
    deaths: &[Death],
) -> Result<(), volume::Error> {
    work.volume.update_ledger(store, FACT.name(), |ledger| {
        ledger.deaths = deaths.to_vec();
        ledger.note_attempt(Attempt {
            path: SELF.to_owned(),
            at: Time::from_unix(seconds(now)),
            result: result.to_owned(),
            provider: Names::one(wikidata::BLOCK.name),
            ..Attempt::default()
        });
    })
}

/// The people whose entry the fact about the ids can write. One that is gone, that a merge removed,
/// or that a person edited would be a gap every day.
fn that_can_be_written(work: &Work, deaths: Vec<Death>) -> Vec<Death> {
    let can = |death: &Death| {
        let folder = work.root.join(&death.contributor);
        let held = read_contributor(&folder.join(FILE)).ok().flatten();
        held.is_some_and(|(entry, bytes)| {
            entry.merged_into.is_empty() && edited(&folder, &bytes).is_ok_and(|edited| !edited)
        })
    };
    deaths.into_iter().filter(can).collect()
}

/// The entries whose death in these days is known, each with its date.
fn known(work: &Work, since: &str, today: &str) -> Result<BTreeMap<String, String>, String> {
    let query = "SELECT path, died FROM contributors WHERE library = ? AND died >= ? AND died <= ?";
    pairs(work, query, &[&work.library, since, today])
}

/// The entries of the people in an answer, each with the date of the answer.
fn of_the_library(work: &Work, dead: &Dead) -> Result<BTreeMap<String, String>, String> {
    let mut found: BTreeMap<String, String> = BTreeMap::new();
    for scheme in SCHEMES {
        let Some(named) = dead.get(scheme) else {
            continue;
        };
        let ids: Vec<&str> = named.keys().map(String::as_str).collect();
        for ids in ids.chunks(BATCH) {
            let query = format!(
                "SELECT path, id FROM contributor_ids WHERE library = ? AND scheme = ? AND id IN ({})",
                vec!["?"; ids.len()].join(", ")
            );
            for (path, id) in pairs(
                work,
                &query,
                &[&[work.library.as_str(), scheme], ids].concat(),
            )? {
                let Some(died) = named.get(&id) else { continue };
                let held = found.entry(path).or_default();
                if died > held {
                    *held = died.clone();
                }
            }
        }
    }
    Ok(found)
}

fn pairs(
    work: &Work,
    query: &str,
    parameters: &[&str],
) -> Result<BTreeMap<String, String>, String> {
    let found = work
        .catalog
        .rows(query, params_from_iter(parameters), |row| {
            Ok((row.get(0)?, row.get(1)?))
        });
    Ok(found
        .map_err(|error| error.to_string())?
        .into_iter()
        .collect())
}

/// Makes the rows of the catalog those of the ledger.
fn write_rows(work: &Work) -> Result<(), String> {
    let failed = |error: String| format!("writing the recent deaths of {}: {error}", work.library);
    let attempts: Vec<AttemptRow> = work.folders.recent_deaths().map_err(failed)?;
    if attempts.is_empty() {
        return Ok(());
    }
    work.write_attempts(&attempts).map_err(failed)?;
    let query = format!(
        "SELECT item FROM attempts WHERE library = ? AND concern = '{}'",
        FACT.name()
    );
    let held = work
        .texts(&query, cells![work.library.clone()])
        .map_err(failed)?;
    let gone = held
        .into_iter()
        .filter(|item| !attempts.iter().any(|row| row.item == *item));
    let delete = |item| {
        Statement::new(
            ATTEMPTS.delete(2),
            cells![work.library.clone(), item, FACT.name().to_owned()],
        )
    };
    let gone: Vec<Statement> = gone.map(delete).collect();
    work.catalog
        .apply(&gone)
        .map(drop)
        .map_err(|error| error.to_string())
}

/// The entry with what TMDb says of the death. The day on which the first date was found is when a
/// screen starts to show the person. A date that was found lately, and that TMDb no longer has,
/// goes.
pub(super) fn with_the_death(
    held: &Contributor,
    mut filled: Contributor,
    answer: &Answer,
    now: SystemTime,
) -> Contributor {
    if held.died.is_empty() && !filled.died.is_empty() {
        filled.died_found = day_of(now);
    } else if withdrawn(held, answer, now) {
        filled.died.clear();
        filled.died_found.clear();
    }
    filled
}

/// Whether TMDb took back a recent date. The answer has to be about this person: one that has
/// nobody in it says nothing about a death.
pub(super) fn withdrawn(held: &Contributor, answer: &Answer, now: SystemTime) -> bool {
    !held.died_found.is_empty()
        && held.died >= first_day(now)
        && answer.person.deathday.trim().is_empty()
        && answer.person.id.to_string() == answer.id
}
