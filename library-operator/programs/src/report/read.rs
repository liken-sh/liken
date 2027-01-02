//! What the reporter reads in the catalog.

use std::collections::BTreeMap;
use std::time::SystemTime;

use sqlite_client::Error;
use sqlite_client::rusqlite::types::Value;
use sqlite_client::rusqlite::{self, Connection, Row, params_from_iter};
use volume::Time;

use super::message::{Report, Run, Tally, TitlesMarked, TitlesReadings};
use crate::catalog::fact::{FACTS, Fact};
use crate::catalog::files::VIDEO;
use crate::catalog::gaps::{self, FIGHTS, ReopenTimes, UNRESOLVED, WAITING};
use crate::catalog::{Catalog, TABLES, runs};

/// The runs of each library, in the order of the workers.
pub type Runs = BTreeMap<String, Vec<Run>>;

/// The library that a report is about.
pub struct About<'a> {
    /// The name of the `Database`.
    pub database: &'a str,
    /// The namespace and the name, with a slash between them.
    pub library: &'a str,
    pub now: SystemTime,
    pub reopened: &'a ReopenTimes,
    /// The report before this one.
    pub before: Option<&'a Report>,
}

/// Every library with a row in any table.
pub fn libraries(catalog: &Catalog) -> Result<Vec<String>, Error> {
    let each: Vec<String> = TABLES
        .iter()
        .map(|table| format!("SELECT library FROM {}", table.name))
        .collect();
    catalog.column(&format!("{} ORDER BY 1", each.join(" UNION ")), &[])
}

/// How many rows each table has.
pub fn totals(catalog: &Catalog) -> Result<BTreeMap<String, u64>, Error> {
    let each: Vec<String> = TABLES
        .iter()
        .map(|table| format!("SELECT '{0}', count(*) FROM {0}", table.name))
        .collect();
    catalog.read(|connection| {
        let found = rows(connection, &each.join(" UNION ALL "), &[], |row| {
            Ok((row.get(0)?, row.get::<_, i64>(1)?.unsigned_abs()))
        })?;
        Ok(found.into_iter().collect())
    })
}

/// The runs of every library.
pub fn runs(catalog: &Catalog) -> Result<Runs, Error> {
    catalog.read(|connection| Ok(all_runs(connection)?))
}

/// Reads one report, from one state of the catalog.
pub fn report(catalog: &Catalog, about: &About<'_>) -> Result<Report, Error> {
    catalog.read(|connection| Ok(read(connection, about)?))
}

fn read(connection: &Connection, about: &About<'_>) -> rusqlite::Result<Report> {
    let library = [Value::from(about.library.to_owned())];
    let count = |sql: &str| one(connection, sql, &library);
    let rows_of = |table: &str| count(&format!("SELECT count(*) FROM {table} WHERE library = ?1"));

    let mut items_by_kind = BTreeMap::new();
    for table in ["movies", "series", "episodes", "franchises"] {
        items_by_kind.insert(table, rows_of(table)?);
    }
    let items = items_by_kind.values().sum();
    let mut report = Report {
        database: about.database.to_owned(),
        titles: items - items_by_kind["episodes"],
        items,
        files: rows_of("files")?,
        items_by_kind,
        runs: all_runs(connection)?
            .remove(about.library)
            .unwrap_or_default(),
        ..Report::default()
    };
    if let Some(walk) = report.runs.iter().find(|run| run.worker == runs::SCAN) {
        report.last_walk = walk.finished;
        report.unidentified = walk.unidentified;
        report.removed_last_sweep = walk.removed;
        report.walking = walk.started > walk.finished;
    }
    report.last_change = last_change(&report, about);

    for (fact, name) in FACTS {
        let params = gaps::params(fact, about.library, about.now, about.reopened.of(fact));
        let gap = format!("SELECT count(*) FROM ({})", gaps::query(fact));
        report.gaps.insert(name, one(connection, &gap, &params)?);
        // The operator takes the episodes out of this gap when the provider that answers for the
        // library has no ratings of episodes.
        if fact == Fact::RatingImdb {
            let episodes = format!("{gap} WHERE id LIKE 'episode:%'");
            report
                .episode_gaps
                .insert(name, one(connection, &episodes, &params)?);
        }
    }
    for (fact, oldest, miss) in oldest_attempts(connection, &library)? {
        if let Some(miss) = miss {
            report
                .oldest_misses
                .insert(fact.clone(), Time::from_unix(miss));
        }
        report.oldest_attempts.insert(fact, Time::from_unix(oldest));
    }
    report.waiting = count(WAITING)?;
    report.unresolved = count(UNRESOLVED)?;
    report.fights = count(FIGHTS)?;
    report.titles_marked = titles_marked(connection, &library)?;
    report.titles_readings = titles_readings(connection, &library)?;
    report.tallies = tallies(connection, &library)?;
    Ok(report)
}

/// The report before this one says when the counts changed. The first report of this process has none,
/// and takes the time of the last walk.
fn last_change(report: &Report, about: &About<'_>) -> Time {
    let counts = |report: &Report| (report.titles, report.items, report.files);
    match about.before {
        None => report.last_walk,
        Some(before) if counts(before) == counts(report) => before.last_change,
        Some(_) => about.now.into(),
    }
}

/// A time as the tables have it, where 0 is none.
fn time(seconds: i64) -> Time {
    if seconds == 0 {
        Time::default()
    } else {
        Time::from_unix(seconds)
    }
}

fn all_runs(connection: &Connection) -> rusqlite::Result<Runs> {
    let query = "SELECT library, worker, job, started, finished, unidentified, removed, failure
         FROM runs ORDER BY library, worker";
    let all = rows(connection, query, &[], |row| {
        let run = Run {
            worker: row.get(1)?,
            job: row.get(2)?,
            started: time(row.get(3)?),
            finished: time(row.get(4)?),
            unidentified: row.get(5)?,
            removed: row.get(6)?,
            failure: row.get(7)?,
        };
        Ok((row.get::<_, String>(0)?, run))
    })?;
    let mut runs = Runs::new();
    for (library, run) in all {
        runs.entry(library).or_default().push(run);
    }
    Ok(runs)
}

/// Each fact with the time of its oldest attempt, and of the oldest one that did not find its answer.
fn oldest_attempts(
    connection: &Connection,
    library: &[Value],
) -> rusqlite::Result<Vec<(String, i64, Option<i64>)>> {
    let query = "SELECT concern, min(at), min(CASE WHEN result != 'found' THEN at END)
         FROM attempts WHERE library = ?1 AND concern != '' GROUP BY concern";
    rows(connection, query, library, |row| {
        Ok((row.get(0)?, row.get(1)?, row.get(2)?))
    })
}

/// A provider's mark with a start is what the model learns from. The estimates and the model's own
/// placements come from the model and from such marks.
fn titles_marked(connection: &Connection, library: &[Value]) -> rusqlite::Result<TitlesMarked> {
    let query = "SELECT count(DISTINCT m.path), count(DISTINCT COALESCE(e.series, i.item, m.path))
         FROM marks AS m
         JOIN attempts AS a ON a.library = m.library AND a.item = m.path
           AND a.concern = 'titles' AND a.result = 'found'
         LEFT JOIN file_items AS i ON i.library = m.library AND i.path = m.path
         LEFT JOIN episodes AS e ON e.library = i.library AND e.id = i.item
         WHERE m.library = ?1 AND m.kind = 'credits' AND m.start_ms IS NOT NULL
           AND m.source NOT IN ('estimate', 'faces', 'titles')";
    connection
        .prepare_cached(query)?
        .query_row(params_from_iter(library), |row| {
            Ok(TitlesMarked {
                videos: row.get(0)?,
                groups: row.get(1)?,
            })
        })
}

fn titles_readings(connection: &Connection, library: &[Value]) -> rusqlite::Result<TitlesReadings> {
    let query = format!(
        "SELECT count(*), IFNULL(max(a.at), 0) FROM files AS f
         JOIN attempts AS a ON a.library = f.library AND a.item = f.path
           AND a.concern = 'titles' AND a.result = 'found'
         WHERE f.library = ?1 AND f.type = '{VIDEO}' AND f.role = 'primary' AND f.present = 1"
    );
    let placements = "SELECT count(*) FROM marks WHERE library = ?1 AND ordinal = -3
         AND kind = 'credits-placement' AND source = 'titles'";
    let (readings, newest) = connection
        .prepare_cached(&query)?
        .query_row(params_from_iter(library), |row| {
            Ok((row.get(0)?, row.get(1)?))
        })?;
    Ok(TitlesReadings {
        readings,
        newest_reading: time(newest),
        placements: one(connection, placements, library)?,
    })
}

/// The counts of the last two runs of each worker. The operator adds the counts of a run to its
/// metrics once, so the older ones say nothing new to it.
fn tallies(connection: &Connection, library: &[Value]) -> rusqlite::Result<Vec<Tally>> {
    let query = "WITH last AS (SELECT worker, job, started,
           row_number() OVER (PARTITION BY worker ORDER BY started DESC, job DESC) AS place
           FROM (SELECT DISTINCT worker, job, started FROM tallies WHERE library = ?1))
         SELECT t.worker, t.job, t.container, t.started, t.metric, t.labels, t.value
         FROM tallies AS t JOIN last ON t.worker = last.worker AND t.job = last.job AND t.started = last.started
         WHERE t.library = ?1 AND last.place <= 2
         ORDER BY t.worker, t.job, t.started, t.container, t.metric, t.labels";
    rows(connection, query, library, |row| {
        Ok(Tally {
            worker: row.get(0)?,
            job: row.get(1)?,
            container: row.get(2)?,
            started: time(row.get(3)?),
            metric: row.get(4)?,
            labels: labels(&row.get::<_, String>(5)?),
            value: row.get(6)?,
        })
    })
}

/// Reads labels such as `fact=poster,result=found`.
fn labels(text: &str) -> Option<BTreeMap<String, String>> {
    let pairs = text.split(',').filter_map(|pair| pair.split_once('='));
    (!text.is_empty()).then(|| {
        pairs
            .map(|(name, value)| (name.to_owned(), value.to_owned()))
            .collect()
    })
}

fn one(connection: &Connection, sql: &str, params: &[Value]) -> rusqlite::Result<i64> {
    connection
        .prepare_cached(sql)?
        .query_row(params_from_iter(params), |row| row.get(0))
}

fn rows<T>(
    connection: &Connection,
    sql: &str,
    params: &[Value],
    read: impl FnMut(&Row<'_>) -> rusqlite::Result<T>,
) -> rusqlite::Result<Vec<T>> {
    connection
        .prepare_cached(sql)?
        .query_map(params_from_iter(params), read)?
        .collect()
}
