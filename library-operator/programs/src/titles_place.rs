//! The Job that places the end titles of one library, with the model that the library fitted. It runs
//! `titles place` once over every reading, because the tool places the episodes of a folder together.
//! The places go into the marks of the catalog, and the estimates of the marks follow from them. The
//! operator reads the result on the bus.

mod rows;
mod tool;

#[cfg(test)]
mod tests;

use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::time::Duration;

use serde::{Serialize, Serializer};
use volume::Time;
use volume::names::LIKEN;
use work::bus;
use work::job::{Library, counted};

use crate::Program;
use crate::catalog::runs::RunRow;
use crate::catalog::table::Stored;
use crate::catalog::{Catalog, HANDOFF_VARIABLE, LONGEST_WAIT, SYNC_VARIABLE, handoff};
use crate::log::Log;
use crate::marks::derive::{LANGUAGES_VARIABLE, derive};
use crate::modes::Mode;
use crate::opaque::opaque_text;
use rows::{Reading, Written};
use tool::{Failed, Tool};

pub const MODE: Mode = Mode {
    name: "titles-place",
    does: "Places the end titles of a library with its model.",
    run,
};

/// When the model was fitted. The file of the model has no time, so the operator gives it, and reads
/// it again in the result.
const MODEL_VARIABLE: &str = "TITLES_MODEL_FITTED";

/// How long the tool may take. It takes seconds for a whole library, so the time ends only a run that
/// hangs.
const TIME: Duration = Duration::from_secs(60 * 60);

/// The directory of a library's model, and of the readings beside the videos.
const TITLES: &str = "titles";

/// The result of one run, which the operator keeps in the status of the Library. It starts no second
/// run with the same model and the same readings.
#[derive(Debug, Default, Serialize)]
#[serde(rename_all = "camelCase")]
struct Placed {
    /// The titles that the run placed.
    kind: &'static str,
    #[serde(skip_serializing_if = "String::is_empty")]
    job: String,
    #[serde(serialize_with = "text")]
    at: Time,
    /// `placed`, or `failed` with the reason.
    result: &'static str,
    #[serde(skip_serializing_if = "String::is_empty")]
    reason: String,
    #[serde(skip_serializing_if = "Time::is_zero", serialize_with = "text")]
    model: Time,
    /// The readings of the catalog, and the time of the newest one.
    readings: usize,
    #[serde(skip_serializing_if = "Time::is_zero", serialize_with = "text")]
    newest_reading: Time,
    /// The places in the catalog after the run, those that the model is sure of, the readings that
    /// have no end titles, and the readings that the volume doesn't have.
    placements: usize,
    sure: usize,
    none: usize,
    missing: usize,
}

fn text<S: Serializer>(time: &Time, serializer: S) -> Result<S::Ok, S::Error> {
    serializer.collect_str(time)
}

fn run(program: &Program) -> Result<(), String> {
    Placing::of(program, Tool::of_the_image())?
        .place()
        .map_err(|error| format!("could not place the end titles and publish the result: {error}"))
}

/// One run: its library, its copy of the catalog, and its tool.
struct Placing<'a> {
    program: &'a Program,
    library: Library,
    log: Log,
    catalog: Catalog,
    tool: Tool,
}

impl<'a> Placing<'a> {
    fn of(program: &'a Program, tool: Tool) -> Result<Self, String> {
        let library = Library::of(&program.environment)?;
        Ok(Self {
            program,
            log: program.log.with_root(&library.root.to_string_lossy()),
            library,
            catalog: Catalog::of_the_container(program)?,
            tool,
        })
    }

    /// An error makes the Job run again. A missing model and a tool that fails are no errors but
    /// results, because the next run would have the same model and the same readings.
    fn place(&self) -> Result<(), String> {
        let environment = &self.program.environment;
        let wait = |variable| environment.duration(variable, LONGEST_WAIT);
        self.catalog.catch_up(wait(SYNC_VARIABLE))?;

        let library = format!("{}/{}", self.library.namespace, self.library.name);
        let mut run = RunRow {
            worker: MODE.name.to_owned(),
            job: self.library.job.clone(),
            started: self.now().unix(),
            ..RunRow::default()
        };
        self.catalog
            .write(vec![run.row(&library)])
            .map_err(|error| format!("could not write the run: {error}"))?;
        let readings = rows::readings(&self.catalog, &library)
            .map_err(|error| format!("could not read which videos have a reading: {error}"))?;
        let held = rows::placements(&self.catalog, &library)
            .map_err(|error| format!("could not read the placements: {error}"))?;

        let mut placed = Placed {
            kind: "end-titles",
            job: self.library.job.clone(),
            result: "placed",
            model: Time::parse(environment.text(MODEL_VARIABLE)).unwrap_or_default(),
            readings: readings.len(),
            newest_reading: readings.iter().map(|one| one.at).max().unwrap_or_default(),
            placements: held.len(),
            ..Placed::default()
        };
        match self.answers(&readings, &mut placed) {
            // A Job that somebody deletes says nothing, and the next one places.
            Err(_) if self.program.ending.came() => self.program.ending.check()?,
            Err(error) => {
                self.log
                    .line(&format!("could not place the end titles: {error}"));
                // The reason is in the status of the Library, so it has no name of a file.
                let root = self.library.root.to_string_lossy();
                placed.result = "failed";
                placed.reason = opaque_text(&error.reason(), &[&root]);
            }
            Ok(answers) => {
                let written = rows::write(&self.catalog, &library, &answers, held)
                    .map_err(|error| format!("could not write the placements: {error}"))?;
                self.note(answers.len(), &written, &mut placed);
                derive(
                    &self.catalog,
                    &library,
                    &environment.names(LANGUAGES_VARIABLE),
                )?;
            }
        }

        placed.at = self.now();
        run.finished = placed.at.unix();
        run.failure = placed.reason.clone();
        let within = wait(HANDOFF_VARIABLE);
        handoff::hand_off(&self.catalog, &library, &run, &self.log, within)?;
        let topic = format!("{}/libraries/{library}/{}", self.library.topics, MODE.name);
        let payload = serde_json::to_vec(&placed).map_err(|error| error.to_string())?;
        let (log, ending) = (&self.log, &self.program.ending);
        bus::publish(&self.library, MODE.name, &topic, payload, log, ending)
    }

    /// The answer of the tool for each reading that the volume has, by the path of the video under
    /// the root. The tool fails for all videos when one has no reading, so those are left out.
    fn answers(&self, readings: &[Reading], placed: &mut Placed) -> Result<rows::Answers, Failed> {
        let model = self
            .library
            .root
            .join(LIKEN)
            .join(TITLES)
            .join("model.json");
        if let Err(error) = model.metadata() {
            return Err(Failed::other(if error.kind() == ErrorKind::NotFound {
                "the volume holds no model at .liken/titles/model.json under the root".to_owned()
            } else {
                format!("could not read the model: {error}")
            }));
        }
        let videos: Vec<&str> = readings
            .iter()
            .map(|reading| reading.path.as_str())
            .filter(|path| reading_of(&self.library.root.join(path)).exists())
            .collect();
        placed.missing = readings.len() - videos.len();
        if videos.is_empty() {
            return Ok(rows::Answers::new());
        }
        self.log.line(&format!(
            "placing the end titles of {} with the model fitted at {}",
            counted(videos.len(), "reading"),
            placed.model
        ));
        self.tool
            .place(&self.library.root, &videos, &model, &self.program.ending)
    }

    fn note(&self, answers: usize, written: &Written, placed: &mut Placed) {
        placed.placements = written.placements;
        placed.sure = written.sure;
        placed.none = answers - written.placements;
        self.log.line(&format!(
            "placed the end titles of {}: {}, {} of them sure, and {} with no end titles; wrote {} and deleted {}",
            counted(answers, "reading"),
            counted(placed.placements, "placement"),
            placed.sure,
            placed.none,
            counted(written.changed, "row"),
            written.deleted
        ));
    }

    fn now(&self) -> Time {
        self.program.clock.now().into()
    }
}

/// The file of a video's reading.
fn reading_of(video: &Path) -> PathBuf {
    let mut name = video.file_name().unwrap_or_default().to_owned();
    name.push(".jsonl");
    let folder = video.parent().unwrap_or(video);
    folder.join(LIKEN).join(TITLES).join(name)
}
