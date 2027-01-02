//! The run of a phase.
//!
//! All phases of a Job start together, and each works on a title as soon as the phases before it
//! wrote the title's rows. So a phase runs its facts in passes. Between two passes it waits for a
//! change of a table that a gap of it reads, or for a mark of another phase. It ends when every
//! phase that it needs has ended, and a pass after that left nothing new in the gap.

use std::collections::BTreeMap;
use std::io::{self, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::sync::Arc;
use std::time::Duration;

use sqlite_client::{Stop, Until};

use super::tallies::Tallies;
use super::{FactRun, Work};
use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::fact::Fact;
use crate::catalog::gaps;
use crate::phases::{Board, PHASE_NEEDS_VARIABLE, PHASES_VARIABLE, SCAN_PHASE, Watch};
use crate::walk::Folders;

const CONTAINER_VARIABLE: &str = "LIBRARY_CONTAINER";
const WORKER_VARIABLE: &str = "LIBRARY_WORKER";

/// How long the phases below start new work in one run. The download of one trailer takes up to ten
/// minutes, and the first read of a library's dialogue takes hours. The Job would pass its deadline,
/// and the folders of a webhook would wait behind it. What is left is a gap for the next Job.
const TIME_LIMIT: Duration = Duration::from_secs(15 * 60);
const WITH_A_TIME_LIMIT: [&str; 4] = ["trailer-files", "probe", "color", "dialogue"];

/// The time from a change to the pass that reads it, so that a walk which writes a thousand rows
/// costs one pass.
const SETTLE: Duration = Duration::from_secs(1);

/// How long the copy of this machine may take to get the edits of the others. It is enough for the
/// first copy of a whole namespace.
const SYNC_TIMEOUT: Duration = Duration::from_secs(30 * 60);
const SYNC_TIMEOUT_VARIABLE: &str = "SYNC_TIMEOUT";

/// One container of a Job.
pub(super) struct Phase {
    /// The name of the container, which is that of the phase.
    name: String,
    worker: String,
    /// The phases that open the gaps of this one.
    needs: Vec<String>,
    /// None where the pod has no volume for the phases. The facts then run once.
    board: Option<Board>,
}

impl Phase {
    pub(super) fn of(program: &Program) -> Result<Self, String> {
        let environment = &program.environment;
        Ok(Self {
            name: environment.text(CONTAINER_VARIABLE).to_owned(),
            worker: environment
                .required(WORKER_VARIABLE, "the worker whose run this is")?
                .to_owned(),
            needs: environment.names(PHASE_NEEDS_VARIABLE),
            board: Board::of(environment.text(PHASES_VARIABLE)),
        })
    }

    /// Runs the facts, and leaves the mark of the phase. A phase that fails is no error of the
    /// process: the Job goes on, its close container notes the failure, and the gaps stay open. A
    /// phase that was told to stop leaves no mark, because its Job starts it again.
    pub(super) fn run(
        mut self,
        program: &Program,
        catalog: Catalog,
        folders: Result<Folders, String>,
        facts: &[&FactRun],
    ) -> Result<(), String> {
        if let Some(board) = &mut self.board {
            board.start(&self.name)?;
        }
        let worked = folders.and_then(|folders| {
            let tallies = Tallies::new(program, &catalog, &self.worker, &self.name);
            // The counts go to the catalog when this is dropped, and now and then before it.
            let _recording = tallies.record(&program.log)?;
            let work = Arc::new(Work::new(
                program,
                catalog,
                folders,
                &self.name,
                tallies.clone(),
            ));
            let filled = self.fill(&work, facts);
            work.catalog.log_left_out(&program.log);
            filled
        });
        if program.ending.came() {
            return worked;
        }
        let Some(mut board) = self.board.take() else {
            return worked;
        };
        if let Err(error) = &worked {
            program
                .log
                .line(&format!("the {} phase failed: {error}", self.name));
        }
        board.finish(&self.name, worked.as_ref().copied().map_err(String::as_str))
    }

    fn fill(&self, work: &Arc<Work>, facts: &[&FactRun]) -> Result<(), String> {
        // The wait can take minutes on a machine that never had the catalog.
        work.say("waiting for the catalog of this machine to have the edits of the others");
        let began = work.clock.running();
        work.catalog.catch_up(
            work.environment
                .duration(SYNC_TIMEOUT_VARIABLE, SYNC_TIMEOUT),
        )?;
        let took = work.clock.running().saturating_sub(began);
        work.say(&format!(
            "the catalog was complete after {} s",
            took.as_secs()
        ));
        let all: Vec<Fact> = facts.iter().map(|run| run.fact).collect();
        let Some(board) = &self.board else {
            super::imdb::start_reads(work, &all);
            return pass(work, facts);
        };
        if self.needs.iter().any(|need| need == SCAN_PHASE) && !walked(board, work)? {
            work.say(&format!(
                "the walk failed, so the {} phase does nothing until a walk succeeds",
                self.name
            ));
            return Ok(());
        }
        // They run beside the facts, so a large file delays no other value.
        super::imdb::start_reads(work, &all);
        self.passes(work, board, facts)
    }

    fn passes(&self, work: &Arc<Work>, board: &Board, facts: &[&FactRun]) -> Result<(), String> {
        if WITH_A_TIME_LIMIT.contains(&self.name.as_str()) {
            work.stop_starting_after(TIME_LIMIT);
        }
        let gaps = gaps_of(facts);
        // The events come before the first read of the gap, so no change is between the two.
        let events = Events::of(work, board, &gaps::tables(&gaps))?;
        let mut last = None;
        let mut passed_since_the_end = false;
        loop {
            if !work.may_start() {
                work.say(&format!(
                    "the {} phase reached its time limit of {} minutes",
                    self.name,
                    TIME_LIMIT.as_secs() / 60
                ));
                return Ok(());
            }
            // A phase that failed has ended too: no more of its rows come.
            let ended = board.all_ended(&self.needs).is_some();
            let gap = read(work, &gaps)?;
            let empty = gap.values().all(Vec::is_empty);
            // A gap that did not change holds only what the last pass left: titles outside the
            // folders of this Job, and titles that a fact could not work on.
            if !empty && (last.as_ref() != Some(&gap) || (ended && !passed_since_the_end)) {
                pass(work, facts)?;
                last = Some(gap);
                passed_since_the_end |= ended;
                continue;
            }
            if ended {
                return Ok(());
            }
            events.next(work)?;
        }
    }
}

/// Waits until the walk of this Job ended, and says whether it succeeded.
///
/// The walk writes the rows of some titles, and then the attempts from their ledgers. A phase that
/// reads its gap between the two asks a provider again about each title, and before the first walk
/// of a library that is every title. After a walk that failed, attempts can still be missing.
fn walked(board: &Board, work: &Work) -> Result<bool, String> {
    Ok(board
        .wait_for(&[SCAN_PHASE.to_owned()], &work.ending)?
        .is_empty())
}

/// Every gap that the facts fill: their own, and those of the facts that run with them. A phase
/// whose only work is the merge of two people still has to see it.
fn gaps_of(facts: &[&FactRun]) -> Vec<Fact> {
    let run: Vec<Fact> = facts.iter().map(|run| run.fact).collect();
    let with_them = [Fact::ContributorMerge, Fact::CreditsMove];
    let with_them = with_them
        .into_iter()
        .filter(|gap| run.contains(&gap.run_by()));
    run.iter().copied().chain(with_them).collect()
}

fn read(work: &Work, gaps: &[Fact]) -> Result<BTreeMap<Fact, Vec<String>>, String> {
    let sorted = |gap: &Fact| {
        let mut keys = work.gap(*gap)?;
        keys.sort_unstable();
        Ok((*gap, keys))
    };
    gaps.iter().map(sorted).collect()
}

fn pass(work: &Arc<Work>, facts: &[&FactRun]) -> Result<(), String> {
    for run in facts {
        (run.run)(work).map_err(|error| format!("the {} fact failed: {error}", run.fact.name()))?;
    }
    Ok(())
}

/// What a phase waits for between two passes: the marks of the other phases, and the changes of
/// the tables.
struct Events {
    marks: Watch,
    /// Has a byte once a table changed.
    changed: UnixStream,
    stop: Stop,
}

impl Events {
    fn of(work: &Work, board: &Board, tables: &[&str]) -> Result<Self, String> {
        let broken = |error: io::Error| format!("following the changes of the catalog: {error}");
        let (changed, ring) = UnixStream::pair().map_err(broken)?;
        changed.set_nonblocking(true).map_err(broken)?;
        ring.set_nonblocking(true).map_err(broken)?;
        let events = Self {
            marks: board.watch()?,
            changed,
            stop: Stop::new().map_err(|error| error.to_string())?,
        };
        let now = work
            .catalog
            .store()
            .read(|_| Ok(()))
            .map_err(|error| error.to_string())?
            .1;
        let changes = work.catalog.store().changes(tables, now);
        let (until, log) = (events.stop.only(), work.log.clone());
        std::thread::spawn(move || follow(changes, &until, &ring, &log));
        Ok(events)
    }

    /// Waits for the next event, and then until the writes of a burst are in the catalog. It also
    /// returns when the time limit of the phase passed.
    fn next(&self, work: &Work) -> Result<(), String> {
        let files = [self.marks.as_fd(), self.changed.as_fd()];
        if !work.ending.wait_for(&files, work.time_to_start())? {
            return Ok(());
        }
        work.clock.wait(&work.ending, SETTLE)?;
        self.marks.seen();
        let mut bytes = [0; 64];
        while (&self.changed)
            .read(&mut bytes)
            .is_ok_and(|length| length > 0)
        {}
        Ok(())
    }
}

impl Drop for Events {
    fn drop(&mut self) {
        self.stop.stop();
    }
}

fn follow(
    mut changes: sqlite_client::Changes,
    until: &Until,
    ring: &UnixStream,
    log: &crate::log::Log,
) {
    loop {
        let news = changes.next(until);
        // A full socket already has a byte for the reader.
        let _ = (&*ring).write(&[1]);
        if let Err(error) = news {
            if error.ended().is_none() {
                log.line(&format!("the changes of the catalog ended: {error}"));
            }
            return;
        }
    }
}

#[cfg(test)]
mod tests;
