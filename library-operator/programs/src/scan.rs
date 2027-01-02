//! The mode `scan`: the walk of a library, or of the folders that a webhook named, as the first
//! phase of a library `Job`.

use std::path::{Path, PathBuf};
use std::time::Duration;

use volume::{Kind, Volume, title_folder_of};

use crate::Program;
use crate::catalog::days::seconds;
use crate::catalog::handoff::hand_off;
use crate::catalog::runs::{RESCAN, RunRow, SCAN};
use crate::catalog::table::Stored;
use crate::catalog::{Catalog, HANDOFF_VARIABLE, LONGEST_WAIT, SYNC_VARIABLE};
use crate::cells;
use crate::http::Agent;
use crate::log::Log;
use crate::modes::Mode;
use crate::notes;
use crate::opaque::opaque_text;
use crate::phases::{Board, PHASES_VARIABLE, SCAN_PHASE};
use crate::themes::subgenres;
use crate::walk::{
    self, Folders, Rescanned, Rows, Unfinished, Walked, franchises, full, full_of_franchises,
};

pub const MODE: Mode = Mode {
    name: "scan",
    does: "Writes what is on the volume of a Library into the catalog.",
    run,
};

/// The volume with the pictures of the franchises. Only a library of franchises has one.
const ART_VARIABLE: &str = "LIBRARY_ART";
/// Whether the operator knows of an earlier walk of the library.
const WALKED_BEFORE_VARIABLE: &str = "LIBRARY_WALKED_BEFORE";
/// Whether the Library has webhooks, which tell what the walk changed.
const NOTE_VIDEOS_VARIABLE: &str = "LIBRARY_NOTE_VIDEOS";

/// How long the counts of an earlier Job stay.
const TALLIES_STAY: Duration = Duration::from_secs(48 * 60 * 60);

fn run(program: &Program) -> Result<(), String> {
    let board = Board::of(program.environment.text(PHASES_VARIABLE));
    let outcome = match board {
        None => Scan::of_the_container(program).and_then(Scan::alone),
        Some(board) => as_a_phase(program, board),
    };
    outcome.map_err(|error| format!("the scan job failed: {error}"))
}

/// The other phases wait for the mark of this one, so an error of any kind leaves one.
///
/// A walk that failed is no error of the container: the other phases have work without it, and the
/// row of the run says why it failed. An error before the walk is one, and Kubernetes starts the
/// `Job` again.
fn as_a_phase(program: &Program, mut board: Board) -> Result<(), String> {
    board.start(SCAN_PHASE)?;
    if let Err(error) = subgenres::of_the_container(&program.environment) {
        // Another try would read the same list.
        return board.finish(SCAN_PHASE, Err(&error));
    }
    let scanned = Scan::of_the_container(program).and_then(|scan| scan.phase(&board));
    if program.ending.came() {
        // Nobody reads the marks of a pod that ends.
        return scanned.and_then(|walked| walked);
    }
    match &scanned {
        Ok(walked) => board.finish(SCAN_PHASE, walked.as_ref().copied().map_err(String::as_str)),
        Err(error) => {
            board.finish(SCAN_PHASE, Err(error))?;
            Err(error.clone())
        }
    }
}

struct Scan<'a> {
    program: &'a Program,
    log: Log,
    catalog: Catalog,
    folders: Folders,
    art: PathBuf,
    /// The folders that the Job names, and none for the whole library.
    asked: Vec<String>,
}

/// What the walk of this Job did. A walk that failed can have done a part.
#[derive(Debug, Default)]
struct Done {
    removed: usize,
    unidentified: usize,
    /// Whether the walk read the whole library.
    is_whole: bool,
    found: Rows,
}

impl<'a> Scan<'a> {
    fn of_the_container(program: &'a Program) -> Result<Self, String> {
        let environment = &program.environment;
        let folders = Folders::of_the_container(environment)?;
        let log = program.log.with_root(&folders.root.to_string_lossy());
        log.line(&format!(
            "{} is a {} library at {}",
            folders.library,
            folders.kind.name(),
            folders.root.display()
        ));
        Ok(Self {
            program,
            log,
            catalog: Catalog::of_the_container(program)?.paced(),
            folders,
            art: environment.text(ART_VARIABLE).into(),
            asked: walk::asked_folders(environment),
        })
    }

    /// The whole Job in this container.
    fn alone(self) -> Result<(), String> {
        let within = self
            .program
            .environment
            .duration(HANDOFF_VARIABLE, LONGEST_WAIT);
        let (run, _, walked) = self.job()?;
        hand_off(
            &self.catalog,
            &self.folders.library,
            &run,
            &self.log,
            within,
        )?;
        walked
    }

    /// The walk, and what it leaves for the last container. The inner result is that of the walk.
    fn phase(mut self, board: &Board) -> Result<Result<(), String>, String> {
        let environment = &self.program.environment;
        // In a copy that lacks rows, each video that it lacks would be a new one for the webhooks, and
        // a volume that is not all there would look as if it were.
        self.catalog
            .catch_up(environment.duration(SYNC_VARIABLE, LONGEST_WAIT))?;
        // The first walk finds every video, and none of them is a change.
        let was_walked = environment.text(WALKED_BEFORE_VARIABLE) == "true" && self.was_walked();
        let is_noted = was_walked
            && !environment.text(NOTE_VIDEOS_VARIABLE).is_empty()
            && self.note_videos(board);

        // A walk of everything also looks for what the videos that are gone left behind.
        self.folders.sweeps = true;
        let (done, walked) = match self.recorded_walk() {
            Ok(ended) => ended,
            Err(error) => (Done::default(), Err(error)),
        };
        if self.program.ending.came() {
            return Ok(walked);
        }
        let root = &self.folders.root;
        if is_noted {
            notes::write_scope(board, self.asked.is_empty() || done.is_whole, &self.log);
        }
        notes::write_partials(board, root, &done.found.stale_partials, &self.log);
        // A walk that failed can have missed a video, so it names nothing to remove.
        if walked.is_ok() && done.is_whole && self.asked.is_empty() && was_walked {
            let Rows {
                orphans,
                temporaries,
                ..
            } = &done.found;
            notes::write_orphans(board, root, orphans, temporaries, &self.log);
        }
        self.catalog.log_left_out(&self.log);
        Ok(walked)
    }

    /// Whether this copy of the catalog has a walk of the whole library that ended well. The operator
    /// can have a report of an earlier `Database`, and this one can be new.
    fn was_walked(&self) -> bool {
        let ended = "SELECT count(*) FROM runs WHERE library = ?1 AND worker = ?2 AND finished > 0 AND failure = ''";
        let key = cells![self.folders.library.clone(), SCAN.to_owned()];
        match self.catalog.count(ended, &key) {
            Ok(count) => count > 0,
            Err(error) => {
                self.log.line(&format!(
                    "could not read the last walk, so this one counts as the first: {error}"
                ));
                false
            }
        }
    }

    fn note_videos(&self, board: &Board) -> bool {
        let folders: Vec<String> = self
            .asked
            .iter()
            .filter_map(|asked| self.title_of(&walk::on_the_volume(&self.folders.root, asked)?))
            .map(|title| self.folders.relative(&title))
            .collect();
        let noted = notes::write_videos(board, &self.catalog, &self.folders.library, &folders);
        if let Err(error) = &noted {
            self.log.line(&format!(
                "could not note the videos before the walk, so this Job posts no webhook: {error}"
            ));
        }
        noted.is_ok()
    }

    fn title_of(&self, path: &Path) -> Option<PathBuf> {
        title_folder_of(&self.folders.root, self.folders.kind, path)
    }

    /// The walk, with the row of its run before and after it.
    fn recorded_walk(&self) -> Result<(Done, Result<(), String>), String> {
        let library = &self.folders.library;
        let (run, done, walked) = self.job()?;
        self.catalog
            .write(vec![run.row(library)])
            .map_err(|error| format!("could not write the finished run of {library}: {error}"))?;
        Ok((done, walked))
    }

    /// Writes that the run began, and walks. The caller writes the row of the finished run, because a
    /// Job of one container writes it only when its other rows are safe.
    fn job(&self) -> Result<(RunRow, Done, Result<(), String>), String> {
        let (program, library) = (self.program, &self.folders.library);
        let worker = if self.asked.is_empty() { SCAN } else { RESCAN };
        let mut run = RunRow {
            worker: worker.to_owned(),
            job: program.environment.text("JOB_NAME").to_owned(),
            started: seconds(program.clock.now()),
            ..RunRow::default()
        };
        self.catalog
            .write(vec![run.row(library)])
            .map_err(|error| format!("could not write the run of {library}: {error}"))?;
        let before = seconds(program.clock.now() - TALLIES_STAY);
        if let Err(error) = self.catalog.sweep_tallies(library, worker, before) {
            self.log.line(&format!(
                "could not sweep the tallies of {library}: {error}"
            ));
        }

        let mut done = Done::default();
        let walked = self.walk(&mut done);
        // A walk that was told to stop read a part, so its run has no end.
        program.ending.check().map_err(String::from)?;
        run.finished = seconds(program.clock.now());
        run.unidentified = i64::try_from(done.unidentified).unwrap_or(i64::MAX);
        run.removed = i64::try_from(done.removed).unwrap_or(i64::MAX);
        if let Err(error) = &walked {
            run.failure = opaque_text(error, &[&self.folders.root.to_string_lossy()]);
        }
        Ok((run, done, walked))
    }

    fn walk(&self, done: &mut Done) -> Result<(), String> {
        if self.folders.kind == Kind::Franchises {
            return self.franchises(done);
        }
        if self.asked.is_empty() {
            return self.whole(done);
        }
        let mut paths = Vec::new();
        for asked in &self.asked {
            let Some(path) = walk::on_the_volume(&self.folders.root, asked) else {
                self.log.line(&format!(
                    "could not map {} onto the volume, walking the whole root",
                    self.folders.opaque(asked.as_ref())
                ));
                return self.whole(done);
            };
            paths.push(path);
        }
        // A title that can't be read doesn't keep the others from it.
        let mut failed = Ok(());
        for path in &paths {
            // A path above the titles, or beside them, is a walk of everything.
            let read = match self.title_of(path) {
                None => self.whole(done),
                Some(title) => self.title(&title, done),
            };
            failed = failed.and(read);
        }
        failed
    }

    fn title(&self, title: &Path, done: &mut Done) -> Result<(), String> {
        let read = walk::rescan(&self.catalog, &self.folders, title, &self.log);
        let rescanned = read.map_err(|error| {
            let named = self.folders.opaque(title);
            let error = format!("could not rescan {named}: {error}");
            self.log.line(&format!("full walk {error}"));
            error
        })?;
        // The run says what the last change removed.
        if rescanned != Rescanned::default() {
            done.removed = rescanned.removed;
        }
        Ok(())
    }

    fn whole(&self, done: &mut Done) -> Result<(), String> {
        done.is_whole = true;
        done.take(full(
            &self.catalog,
            &self.folders,
            &self.program.ending,
            &self.log,
        ))
    }

    /// The pictures come before the walk, because the rows have their paths.
    fn franchises(&self, done: &mut Done) -> Result<(), String> {
        let volume = Volume::new(self.program.environment.text("JOB_NAME"));
        franchises::fetch_art(
            &self.folders.root,
            &self.art,
            &volume,
            &Agent::new(),
            &self.program.clock,
            &self.log,
        );
        done.take(full_of_franchises(
            &self.catalog,
            &self.folders,
            &self.art,
            &self.log,
        ))
    }
}

impl Done {
    fn take(&mut self, walked: Result<Walked, Unfinished>) -> Result<(), String> {
        match walked {
            Ok(walked) => {
                self.removed = walked.removed.unwrap_or(self.removed);
                self.unidentified = walked.unidentified;
                self.found = walked.found;
                Ok(())
            }
            Err(unfinished) => {
                self.found.stale_partials = unfinished.stale_partials;
                Err(unfinished.why)
            }
        }
    }
}

#[cfg(test)]
mod tests;
