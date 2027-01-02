//! The counts of a Job. Prometheus can't read a container that has exited, so the counts go into
//! the table `tallies`, the report takes them from there to the bus, and the operator publishes
//! them as metrics.

use std::collections::BTreeMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::thread::JoinHandle;
use std::time::{Duration, SystemTime};

use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::days::seconds;
use crate::catalog::runs::TallyRow;
use crate::catalog::table::rows_of;
use crate::ending::{EndNow, Ending};
use crate::log::Log;
use crate::providers::Counted;

/// The metrics, by their names in the table.
const ATTEMPTS: &str = "attempts";
const PROVIDER_REQUESTS: &str = "provider_requests";
const PROVIDER_REQUEST_SECONDS: &str = "provider_request_seconds";

/// How often a container writes its counts while it runs, so that one which runs for an hour is
/// visible before its end.
const INTERVAL: Duration = Duration::from_secs(30);

/// The totals since the container started, by metric and labels.
#[derive(Clone)]
pub struct Tallies {
    library: String,
    worker: String,
    job: String,
    container: String,
    started: SystemTime,
    catalog: Catalog,
    totals: Arc<Mutex<BTreeMap<(&'static str, String), f64>>>,
}

impl Tallies {
    pub(super) fn new(program: &Program, catalog: &Catalog, worker: &str, container: &str) -> Self {
        Self {
            library: super::work::library_of(&program.environment),
            worker: worker.to_owned(),
            job: program.environment.text("JOB_NAME").to_owned(),
            container: container.to_owned(),
            started: program.clock.now(),
            catalog: catalog.clone(),
            totals: Arc::default(),
        }
    }

    fn totals(&self) -> MutexGuard<'_, BTreeMap<(&'static str, String), f64>> {
        self.totals.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(super) fn add(&self, metric: &'static str, labels: String, value: f64) {
        *self.totals().entry((metric, labels)).or_default() += value;
    }

    pub(super) fn attempts(&self, fact: &str, result: &str, count: usize) {
        if count > 0 {
            #[allow(clippy::cast_precision_loss)]
            self.add(
                ATTEMPTS,
                format!("fact={fact},result={result}"),
                count as f64,
            );
        }
    }

    pub(super) fn request(&self, counted: &Counted) {
        let provider = counted.provider;
        self.add(
            PROVIDER_REQUESTS,
            format!("provider={provider},status={}", counted.status),
            1.0,
        );
        self.add(
            PROVIDER_REQUEST_SECONDS,
            format!("provider={provider}"),
            counted.took.as_secs_f64(),
        );
    }

    /// Writes the totals. They are kept, so a write that failed is made up by the next one.
    pub(super) fn flush(&self) -> Result<(), String> {
        let row = |((metric, labels), value): (&(&'static str, String), &f64)| {
            self.row(metric, labels, *value)
        };
        let rows: Vec<TallyRow> = self.totals().iter().map(row).collect();
        let written = self.catalog.write(rows_of(&self.library, &rows));
        written.map(drop).map_err(|error| error.to_string())
    }

    fn row(&self, metric: &str, labels: &str, value: f64) -> TallyRow {
        TallyRow {
            worker: self.worker.clone(),
            job: self.job.clone(),
            started: seconds(self.started),
            container: self.container.clone(),
            metric: metric.to_owned(),
            labels: labels.to_owned(),
            value,
        }
    }

    /// Writes the totals at each interval, and once more when the result is dropped.
    pub(super) fn record(&self, log: &Log) -> Result<Recording, String> {
        let (ending, end) =
            Ending::by_hand().map_err(|error| format!("recording the counts: {error}"))?;
        let (tallies, log) = (self.clone(), log.clone());
        let thread = std::thread::spawn(move || {
            while ending.wait(INTERVAL).is_ok() {
                let _ = tallies.flush();
            }
            if let Err(error) = tallies.flush() {
                log.line(&format!("could not write the counts of this run: {error}"));
            }
        });
        Ok(Recording(Some((end, thread))))
    }
}

pub(super) struct Recording(Option<(EndNow, JoinHandle<()>)>);

impl Drop for Recording {
    fn drop(&mut self) {
        if let Some((end, thread)) = self.0.take() {
            drop(end);
            let _ = thread.join();
        }
    }
}

#[cfg(test)]
mod tests;
