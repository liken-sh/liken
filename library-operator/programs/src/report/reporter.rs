//! The reporter: what it has reported, and what it reports next.

use std::collections::{BTreeMap, BTreeSet};
use std::time::Duration;

use progress::{Message, Totals};
use sqlite_client::Cursor;
use volume::Time;

use super::message::Report;
use super::news::{Changed, News, RETRY};
use super::read::{self, About, Runs};
use super::turns::{Turn, Turns};
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::gaps::ReopenTimes;
use crate::ending::Ended;

/// How long the reporter waits for the rows of other nodes before it reports the ones that it has. A
/// Job waits longer, because its work is wrong without them. The next report corrects a wrong one,
/// and a late one leaves the status of a Library as it was.
const CATCH_UP: Duration = Duration::from_secs(10 * 60);

/// Gives a topic its new value, which the broker retains.
pub type Publish<'a> = &'a dyn Fn(&str, Vec<u8>);

/// The topics of one namespace.
pub struct Topics {
    /// Such as `liken/library`.
    pub base: String,
    pub namespace: String,
}

impl Topics {
    pub fn availability(&self) -> String {
        format!("{}/catalogs/{}/availability", self.base, self.namespace)
    }

    fn totals(&self) -> String {
        format!("{}/catalogs/{}/totals", self.base, self.namespace)
    }

    fn report(&self, library: &str) -> String {
        format!("{}/libraries/{library}/status", self.base)
    }

    pub fn refresh_filter(&self) -> String {
        format!("{}/libraries/{}/+/refresh", self.base, self.namespace)
    }

    /// The library whose refresh times a topic has.
    pub fn refreshed<'a>(&self, topic: &'a str) -> Option<&'a str> {
        let library = topic
            .strip_prefix(&self.base)?
            .strip_prefix("/libraries/")?
            .strip_suffix("/refresh")?;
        let name = library.strip_prefix(&self.namespace)?.strip_prefix('/')?;
        (!name.is_empty() && !name.contains('/')).then_some(library)
    }
}

/// A run that ended: its library, its worker, its Job, and when.
type EndedRun = (String, String, String, Time);

pub struct Reporter<'a> {
    program: &'a Program,
    catalog: &'a Catalog,
    /// The name of the `Database`.
    database: &'a str,
    topics: &'a Topics,
    news: &'a News,
    publish: Publish<'a>,
    turns: Turns,
    /// What changed and is not reported yet.
    changed: Changed,
    /// The last report of each library. A library stays in it when its rows are gone.
    reported: BTreeMap<String, Report>,
    refresh: BTreeMap<String, ReopenTimes>,
    /// The runs as the reporter last saw them.
    runs: Runs,
    /// The runs whose rows this copy has.
    complete: BTreeSet<EndedRun>,
    totals: Option<Totals>,
}

impl<'a> Reporter<'a> {
    pub fn new(
        program: &'a Program,
        catalog: &'a Catalog,
        database: &'a str,
        topics: &'a Topics,
        news: &'a News,
        publish: Publish<'a>,
    ) -> Self {
        Self {
            program,
            catalog,
            database,
            topics,
            news,
            publish,
            turns: Turns::default(),
            changed: Changed::default(),
            reported: BTreeMap::new(),
            refresh: BTreeMap::new(),
            runs: Runs::new(),
            complete: BTreeSet::new(),
            totals: None,
        }
    }

    /// Waits until this copy has the edits of the others, and notes the runs that ended before. What
    /// those runs wrote is in the copy then.
    pub fn catch_up(&mut self) -> Result<(), Ended> {
        let runs = read::runs(self.catalog);
        if let Err(error) = &runs {
            self.say(format!("could not read which runs have ended: {error}"))?;
        }
        if let Err(error) = self.catalog.catch_up(CATCH_UP) {
            self.say(format!("reporting from a copy that can lack rows: {error}"))?;
        }
        self.complete = runs
            .iter()
            .flatten()
            .flat_map(|(library, runs)| ended_runs(library, runs))
            .collect();
        Ok(())
    }

    /// Reports every library of the catalog, and says which state of it that was. So a reporter that
    /// has just started gives the broker everything before the next change.
    pub fn survey(&mut self) -> Result<Cursor, Ended> {
        loop {
            let found = self
                .catalog
                .store()
                .read(|_| Ok(()))
                .and_then(|(_, cursor)| {
                    let runs = read::runs(self.catalog)?;
                    Ok((cursor, runs, read::libraries(self.catalog)?))
                });
            match found {
                Ok((cursor, runs, libraries)) => {
                    self.runs = runs;
                    self.fold_news();
                    self.changed = Changed::default();
                    self.report_all(libraries)?;
                    self.count()?;
                    return Ok(cursor);
                }
                Err(error) => {
                    self.say(format!(
                        "could not read the libraries of the catalog: {error}"
                    ))?;
                    self.program.clock.wait(&self.program.ending, RETRY)?;
                }
            }
        }
    }

    /// Does what there is to do, or waits for it.
    pub fn turn(&mut self) -> Result<(), Ended> {
        self.program.ending.check()?;
        self.fold_news();
        let now = self.program.clock.running();
        match self.turns.next(now, self.changed.runs, self.changed.rows) {
            Turn::Runs => self.report_changed_runs(),
            Turn::Everything => {
                self.changed.rows = false;
                self.turns.count_later(now);
                self.report_all(self.reported.keys().cloned().collect())
            }
            Turn::Count => self.count(),
            Turn::Wait(limit) => self.news.wait(&self.program.ending, limit),
        }
    }

    fn fold_news(&mut self) {
        let came = self.news.take();
        self.changed.runs |= came.runs;
        self.changed.rows |= came.rows || !came.refresh.is_empty();
        for (library, times) in came.refresh {
            match times {
                Some(times) => self.refresh.insert(library, times),
                None => self.refresh.remove(&library),
            };
        }
    }

    fn report_changed_runs(&mut self) -> Result<(), Ended> {
        let runs = match read::runs(self.catalog) {
            Ok(runs) => runs,
            Err(error) => {
                self.say(format!("could not read the runs of the catalog: {error}"))?;
                return self.program.clock.wait(&self.program.ending, RETRY);
            }
        };
        self.changed.runs = false;
        let libraries: BTreeSet<&String> = runs.keys().chain(self.runs.keys()).collect();
        let changed: Vec<String> = libraries
            .into_iter()
            .filter(|library| runs.get(*library) != self.runs.get(*library))
            .cloned()
            .collect();
        self.runs = runs;
        self.report(changed)
    }

    /// Reports these libraries and the ones without a row, which the operator publishes refresh times
    /// for. The operator starts no Job of a library before a report of it, so an empty report starts
    /// the first walk.
    fn report_all(&mut self, mut libraries: Vec<String>) -> Result<(), Ended> {
        libraries.extend(self.refresh.keys().cloned());
        libraries.sort();
        libraries.dedup();
        self.report(libraries)
    }

    fn report(&mut self, libraries: Vec<String>) -> Result<(), Ended> {
        let clock = &self.program.clock;
        let began = clock.running();
        for library in libraries {
            // No topic can name a library without a namespace.
            if !library
                .split_once('/')
                .is_some_and(|(namespace, name)| !namespace.is_empty() && !name.is_empty())
            {
                continue;
            }
            match self.complete_report(&library)? {
                Ok(report) => {
                    match serde_json::to_vec(&report) {
                        Ok(payload) => (self.publish)(&self.topics.report(&library), payload),
                        Err(error) => {
                            self.say(format!("could not write the report of {library}: {error}"))?;
                        }
                    }
                    self.reported.insert(library, report);
                }
                // The broker keeps the report that it has.
                Err(error) => self.say(format!("could not read {library}: {error}"))?,
            }
        }
        let now = clock.running();
        self.turns.reported(now, now - began);
        Ok(())
    }

    /// The report of a library from a copy that has the rows of every run in it. A row of the runs can
    /// arrive from another node before the rows that the run wrote.
    fn complete_report(
        &mut self,
        library: &str,
    ) -> Result<Result<Report, sqlite_client::Error>, Ended> {
        loop {
            self.program.ending.check()?;
            let report = read::report(
                self.catalog,
                &About {
                    database: self.database,
                    library,
                    now: self.program.clock.now(),
                    reopened: self.refresh.get(library).unwrap_or(&ReopenTimes::default()),
                    before: self.reported.get(library),
                },
            );
            let is_complete = report.as_ref().map_or(true, |report| {
                ended_runs(library, &report.runs).all(|run| self.complete.contains(&run))
            });
            if is_complete {
                return Ok(report);
            }
            self.catch_up()?;
        }
    }

    /// Publishes how many rows each table has, when that changed. A screen compares its own copy with
    /// it, and a count of too few rows would make every screen look complete. So the reporter says
    /// nothing before the first report, or while the copy has no row since its start.
    fn count(&mut self) -> Result<(), Ended> {
        self.turns.counted();
        let tables = match read::totals(self.catalog) {
            Ok(tables) => tables,
            Err(error) => {
                self.turns.count_later(self.program.clock.running());
                return self.say(format!("could not count the rows of the catalog: {error}"));
            }
        };
        let is_empty = tables.values().all(|rows| *rows == 0);
        if self.reported.is_empty() || (self.totals.is_none() && is_empty) {
            return Ok(());
        }
        let totals = Totals { tables };
        if self.totals.as_ref() != Some(&totals) {
            (self.publish)(&self.topics.totals(), totals.payload());
            self.totals = Some(totals);
        }
        Ok(())
    }

    /// Writes a line about a failure. At the end, every wait fails, and that says nothing.
    fn say(&self, line: String) -> Result<(), Ended> {
        self.program.ending.check()?;
        self.program.log.line(&line);
        Ok(())
    }
}

fn ended_runs<'r>(
    library: &'r str,
    runs: &'r [super::message::Run],
) -> impl Iterator<Item = EndedRun> + 'r {
    runs.iter()
        .filter(|run| !run.finished.is_zero())
        .map(move |run| {
            (
                library.to_owned(),
                run.worker.clone(),
                run.job.clone(),
                run.finished,
            )
        })
}
