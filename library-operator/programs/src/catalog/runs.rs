//! What the Jobs of a library leave about themselves: the last run of each worker, and its counts.

use super::Catalog;
use super::table::{Row, Statement, Stored, Table};
use crate::cells;

pub static RUNS: Table = Table::new(
    "runs",
    &["worker"],
    &[
        "job",
        "started",
        "finished",
        "unidentified",
        "removed",
        "failure",
    ],
    None,
);
pub static TALLIES: Table = Table::new(
    "tallies",
    &["worker", "job", "started", "container", "metric", "labels"],
    &["value"],
    None,
);

/// The workers that have a run of their own. All phases after the walk are one.
pub const SCAN: &str = "scan";
pub const RESCAN: &str = "rescan";
pub const CLEANUP: &str = "cleanup";
pub const ENRICH: &str = "enrich";
/// The delivery of the webhooks, which the last container of a Job makes.
pub const WEBHOOKS: &str = "webhooks";

/// The last run of one worker.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct RunRow {
    pub worker: String,
    pub job: String,
    /// In Unix seconds. 0 in `finished` is a run that goes on.
    pub started: i64,
    pub finished: i64,
    pub unidentified: i64,
    pub removed: i64,
    /// Why the run failed, and empty for one that did its work.
    pub failure: String,
}

impl Stored for RunRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &RUNS,
            cells![
                library.to_owned(),
                self.worker.clone(),
                self.job.clone(),
                self.started,
                self.finished,
                self.unidentified,
                self.removed,
                self.failure.clone(),
            ],
        )
    }
}

/// One count of one container of a run.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct TallyRow {
    pub worker: String,
    pub job: String,
    pub started: i64,
    pub container: String,
    pub metric: String,
    /// Each label as `name=value`, in the order of the names, with commas between them.
    pub labels: String,
    pub value: f64,
}

impl Stored for TallyRow {
    fn row(&self, library: &str) -> Row {
        Row::new(
            &TALLIES,
            cells![
                library.to_owned(),
                self.worker.clone(),
                self.job.clone(),
                self.started,
                self.container.clone(),
                self.metric.clone(),
                self.labels.clone(),
                self.value,
            ],
        )
    }
}

impl Catalog {
    /// Deletes the counts of the runs of one worker that began before this time.
    pub fn sweep_tallies(&self, library: &str, worker: &str, before: i64) -> Result<(), String> {
        let sweep = Statement::new(
            "DELETE FROM tallies WHERE library = ? AND worker = ? AND started < ?",
            cells![library.to_owned(), worker.to_owned(), before],
        );
        self.apply(&[sweep])
            .map(drop)
            .map_err(|error| error.to_string())
    }
}
