//! The mode `close`: the last container of a Job of a library. It starts with the others and waits
//! until each of them ended. Then it does what needs all of their rows, or the volume that the walk
//! only reads:
//!
//! - It removes what the walk found to remove.
//! - It makes the sets, and the estimates of where credits and intros are.
//! - It publishes the videos that the worker Jobs have to read.
//! - It writes that the run finished, once the rows of the Job are safe on other nodes.
//! - It tells the webhooks of the Library which videos changed.
//!
//! A phase that failed does not fail the Job. Its error goes into the run, and what it left open is
//! work for the next Job.

mod json;
mod leftovers;
mod webhooks;
mod worklists;

use std::path::{Component, Path, PathBuf};
use std::time::{Duration, SystemTime};

use volume::{Kind, Volume};

use crate::Program;
use crate::catalog::days::seconds;
use crate::catalog::files::MARKS;
use crate::catalog::handoff::hand_off;
use crate::catalog::runs::{ENRICH, RunRow};
use crate::catalog::table::{Statement, Stored};
use crate::catalog::{Catalog, HANDOFF_VARIABLE, LONGEST_WAIT, SYNC_VARIABLE};
use crate::cells;
use crate::http::{Agent, Transport};
use crate::log::Log;
use crate::marks::{self, derive};
use crate::modes::Mode;
use crate::opaque::{LIBRARY_MOUNT, opaque_text};
use crate::phases::{Board, PHASE_NEEDS_VARIABLE, PHASES_VARIABLE};
use crate::walk::sets;

pub const MODE: Mode = Mode {
    name: "close",
    does: "Ends the Job of a library, and tells its webhooks what changed.",
    run: |program| run(program, &Agent::new()),
};

/// The facts of this Library that a worker Job reads videos for.
const WORK_LISTS_VARIABLE: &str = "LIBRARY_WORK_LISTS";
/// How long the counts of a run stay, which the metrics of the library read.
const TALLIES_STAY: Duration = Duration::from_secs(48 * 60 * 60);
/// The fact of the titles model, and the source of its marks.
const TITLES: &str = "titles";

struct Close<'a> {
    program: &'a Program,
    /// The log hides each path below the root.
    log: Log,
    namespace: String,
    name: String,
    /// The namespace and the name, as `house/films`.
    library: String,
    kind: String,
    root: PathBuf,
    job: String,
    board: Option<Board>,
    catalog: Catalog,
    hand_off: Duration,
}

fn run(program: &Program, transport: &dyn Transport) -> Result<(), String> {
    Close::of_the_container(program)?
        .close(transport)
        .map_err(|error| format!("the library job failed: {error}"))
}

impl<'a> Close<'a> {
    fn of_the_container(program: &'a Program) -> Result<Self, String> {
        let environment = &program.environment;
        let text = |name| environment.text(name).to_owned();
        let (namespace, name) = (text("LIBRARY_NAMESPACE"), text("LIBRARY_NAME"));
        let root = root_of(environment.text("LIBRARY_ROOT"));
        Ok(Self {
            program,
            log: program.log.with_root(&root.to_string_lossy()),
            library: format!("{namespace}/{name}"),
            namespace,
            name,
            kind: text("LIBRARY_KIND"),
            root,
            job: text("JOB_NAME"),
            board: Board::of(environment.text(PHASES_VARIABLE)),
            catalog: Catalog::of_the_container(program)?,
            hand_off: environment.duration(HANDOFF_VARIABLE, LONGEST_WAIT),
        })
    }

    fn now(&self) -> SystemTime {
        self.program.clock.now()
    }

    fn close(&self, transport: &dyn Transport) -> Result<(), String> {
        let (environment, catalog) = (&self.program.environment, &self.catalog);
        let started = self.now();
        let mut run = RunRow {
            worker: ENRICH.to_owned(),
            job: self.job.clone(),
            started: seconds(started),
            ..RunRow::default()
        };
        // The operator reads from it that the Job runs.
        catalog
            .write(vec![run.row(&self.library)])
            .map_err(|error| format!("could not write the run of {}: {error}", self.library))?;
        self.sweep_tallies(started);
        // Everything below comes out of this copy, so a copy that is behind makes nothing.
        catalog.catch_up(environment.duration(SYNC_VARIABLE, LONGEST_WAIT))?;
        let mut failures = match &self.board {
            Some(board) => board.wait_for(
                &environment.names(PHASE_NEEDS_VARIABLE),
                &self.program.ending,
            )?,
            None => Vec::new(),
        };

        self.remove_leftovers();
        let mut step = |does: &str, what: &str, outcome: Result<(), String>| {
            if let Err(error) = outcome {
                self.log.line(&format!(
                    "could not {does} the {what} of {}: {error}",
                    self.library
                ));
                failures.push(format!("the {what}: {error}"));
            }
        };
        if Kind::named(&self.kind) == Some(Kind::Movies) {
            step("derive", "sets", sets::derive_all(catalog, &self.library));
        }
        let lists = environment.names(WORK_LISTS_VARIABLE);
        if !lists.iter().any(|fact| fact == TITLES) {
            step("delete", "placements", self.delete_placements());
        }
        step("derive", "mark estimates", self.estimate_marks());
        for fact in &lists {
            step("publish", &format!("{fact} work list"), self.publish(fact));
        }

        let finished = self.now();
        run.finished = seconds(finished);
        // The operator shows the text in the status of the Library.
        run.failure = opaque_text(&failures.join("; "), &[&self.root.to_string_lossy()]);
        hand_off(catalog, &self.library, &run, &self.log, self.hand_off)?;
        self.tell_webhooks(transport, started, finished);
        Ok(())
    }

    /// Deletes the counts of the runs that nobody reads any more.
    fn sweep_tallies(&self, now: SystemTime) {
        let worker = self.program.environment.text("LIBRARY_WORKER");
        let before = seconds(now - TALLIES_STAY);
        if let Err(error) = self.catalog.sweep_tallies(&self.library, worker, before) {
            self.log.line(&format!(
                "could not sweep the tallies of {}: {error}",
                self.library
            ));
        }
    }

    /// Deletes the answers of the titles model of a Library that turned its fact off. Nothing would
    /// renew them, and the estimates take them over everything else.
    fn delete_placements(&self) -> Result<(), String> {
        let placements = Statement::new(
            format!(
                "DELETE FROM {} WHERE library = ? AND ordinal = {} \
                 AND kind = '{}' AND source = '{TITLES}'",
                MARKS.name,
                marks::PLACEMENT_ORDINAL,
                marks::CREDITS_PLACEMENT
            ),
            cells![self.library.clone()],
        );
        self.catalog
            .apply(&[placements])
            .map(drop)
            .map_err(|error| error.to_string())
    }

    fn estimate_marks(&self) -> Result<(), String> {
        let languages = self.program.environment.names(derive::LANGUAGES_VARIABLE);
        derive::derive(&self.catalog, &self.library, &languages)
    }

    /// What writes to the library's volume, under the name of this container.
    fn volume(&self) -> Volume {
        let container = self.program.environment.text("LIBRARY_CONTAINER");
        Volume::new(&if self.job.is_empty() || container.is_empty() {
            self.job.clone()
        } else {
            format!("{}-{container}", self.job)
        })
    }
}

/// The folder of the library on its volume, from a path that starts at the volume.
fn root_of(root: &str) -> PathBuf {
    let mut path = PathBuf::from(LIBRARY_MOUNT);
    for part in Path::new(root).components() {
        match part {
            Component::Normal(part) => path.push(part),
            Component::ParentDir if path != Path::new(LIBRARY_MOUNT) => {
                path.pop();
            }
            _ => {}
        }
    }
    path
}

/// A number with what it counts, as `1 video` and `2 videos`.
fn counted(count: usize, what: &str) -> String {
    format!("{count} {what}{}", if count == 1 { "" } else { "s" })
}

#[cfg(test)]
mod tests;
