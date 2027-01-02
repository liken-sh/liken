// The container of a Library's fit Job. It fits the model that places the
// end titles of the Library, on the Library's own volume and nothing else.
// It finds the readings that the workers wrote, takes the label of each
// video from the marks of its folder, and trains on them. A model that
// passes the floor becomes .liken/titles/model.json under the root. The
// result goes to the bus, where the operator reads it.

use std::collections::BTreeSet;
use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

use container::clock::Clock;
use container::ending::Ending;
use container::environment::Environment;
use container::log::Log;
use serde::Serialize;
use volume::Volume;
use volume::names::{LIKEN, TEMPORARY_MARK};
use work::bus;
use work::job::{Library, counted, stamp};
use work::limit::Limit;
use work::pass::{Pass, last_line};
use work::words::Words;

use crate::Error;
use crate::model::{END_TITLES, Model, Score};
use crate::train::{self, Label};
use crate::trees;

const ROLE: &str = "titles-fit";

// How long the fit may take. Plan 96 measured minutes for a library of 1,297
// marked videos, so the time ends only a fit that hangs.
const TIME: Duration = Duration::from_secs(6 * 3600);

// How many threads fit each tree. The container has no CPU limit, so this is
// how much of a node a fit takes.
const THREADS: usize = 4;

// The share of the held-out videos that a model must place within 30 seconds
// of their mark to take the place of the model that the Library has. It stops
// a model of a broken fit, which places almost none there. It doesn't compare
// two models that work: the marks are often minutes from the real start, so a
// good model can score low against them. Plan 96 has the measurements.
const FLOOR: f64 = 0.30;

// The providers whose mark is a label, the better first. TheIntroDB finds a
// mark by the length of the file, and IntroDB by the title alone.
const SOURCES: [&str; 2] = ["theintrodb", "introdb"];

// What one fit left, which is the message on the bus.
#[derive(Debug, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Fit {
    // The titles that the model places.
    kind: &'static str,
    // fitted for a model that the Library has now, rejected for one under the
    // floor, and failed for a fit without a model.
    result: &'static str,
    #[serde(skip_serializing_if = "String::is_empty")]
    reason: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    job: String,
    at: String,
    marked: Marked,
    // The videos that the model was fitted on, and the marks that the fit left
    // out because a first model placed their titles far away and was sure.
    videos: usize,
    left_out: usize,
    // How close the videos that the fit held out came to their marks: the
    // share of them within so many seconds, and the median in seconds.
    held_out: usize,
    within3: f64,
    within10: f64,
    within30: f64,
    median: f64,
}

// The videos with a reading and a mark, and their films and series. The
// operator starts the next fit when these have grown enough.
#[derive(Debug, Default, Serialize)]
struct Marked {
    videos: usize,
    groups: usize,
}

// Runs the container. A failure makes the Job run again.
pub fn run(environment: &Environment, log: &Log, ending: &Ending, clock: &Clock) -> ExitCode {
    let library = match Library::of(environment) {
        Ok(library) => library,
        Err(error) => {
            log.line(&error);
            return ExitCode::FAILURE;
        }
    };
    let log = log.with_root(&library.root.to_string_lossy());
    match fit_and_publish(&library, &log, ending, clock) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            log.line(&format!("the titles fit failed: {error}"));
            ExitCode::FAILURE
        }
    }
}

fn fit_and_publish(
    library: &Library,
    log: &Log,
    ending: &Ending,
    clock: &Clock,
) -> Result<(), Error> {
    let settings = train::Settings {
        records: None,
        placements: None,
        trees: trees::Settings {
            threads: THREADS,
            ..trees::Settings::default()
        },
    };
    let result = fit(library, log, ending, clock, |labels, pass| {
        train::run(labels, &settings, pass)
    })?;
    let payload = serde_json::to_vec(&result)?;
    Ok(bus::publish(
        library,
        ROLE,
        &topic(library),
        payload,
        log,
        ending,
    )?)
}

// Where the operator reads the last fit of the Library.
fn topic(library: &Library) -> String {
    format!(
        "{}/libraries/{}/{}/{ROLE}",
        library.topics, library.namespace, library.name
    )
}

// Fits the model and gives it its name. A fit that fails is a result too,
// because a second run would read the same videos and fit the same model.
pub fn fit(
    library: &Library,
    log: &Log,
    ending: &Ending,
    clock: &Clock,
    train: impl FnOnce(&[Label], &Pass) -> Result<Model, Error>,
) -> Result<Fit, Error> {
    let labels =
        labels(library).map_err(|error| format!("reading the readings under the root: {error}"))?;
    let groups: BTreeSet<&str> = labels.iter().map(|label| label.group.as_str()).collect();
    let mut fit = Fit {
        kind: END_TITLES,
        job: library.job.clone(),
        at: stamp(clock.now()).to_string(),
        marked: Marked {
            videos: labels.len(),
            groups: groups.len(),
        },
        ..Fit::default()
    };
    log.line(&format!(
        "fitting the titles model on {} of {} films and series",
        counted(labels.len(), "video"),
        groups.len()
    ));
    let volume = Volume::new(&library.writer(ROLE));
    let directory = library.root.join(LIKEN).join("titles");
    remove_temporaries(&directory, &volume);
    let words = Words::kept();
    let limit = Limit::of(ending, TIME);
    let pass = Pass {
        volume: &volume,
        host: "",
        limit: &limit,
        words: &words,
    };
    let trained = volume
        .make_directory(&directory)
        .map_err(|error| format!("making the model's directory: {error}").into())
        .and_then(|()| train(&labels, &pass));
    match trained {
        // The next Job fits.
        Err(error) if ending.came() => return Err(error),
        Err(error) => {
            log.line(&format!(
                "could not fit the titles model: {}",
                last_line(&error)
            ));
            words.say(&format!("titles: {error}"));
            (fit.result, fit.reason) = ("failed", words.reason());
        }
        Ok(model) => {
            fit.take(&model);
            // `place` never opens a model below the floor, because such a
            // model is never on the volume.
            if model.held_out.within_30 < FLOOR {
                fit.result = "rejected";
                fit.reason = format!(
                    "the model placed {:.0}% of the {} held-out videos within 30 seconds of their marks, under the floor of {:.0}%",
                    100.0 * fit.within30,
                    fit.held_out,
                    100.0 * FLOOR
                );
                log.line(&format!("left the model as it was: {}", fit.reason));
            } else {
                model
                    .save(&directory.join("model.json"), &volume)
                    .map_err(|error| format!("naming the model: {error}"))?;
                fit.result = "fitted";
                log.line(&format!(
                    "fitted the titles model on {}, and it placed {:.0}% of the {} held-out videos within 10 seconds of their marks and {:.0}% within 30",
                    counted(fit.videos, "video"),
                    100.0 * fit.within10,
                    fit.held_out,
                    100.0 * fit.within30
                ));
            }
        }
    }
    Ok(fit)
}

impl Fit {
    fn take(&mut self, model: &Model) {
        let Score {
            videos,
            within_3,
            within_10,
            within_30,
            median,
        } = model.held_out;
        (self.videos, self.left_out) = (model.trained.videos, model.trained.left_out);
        self.held_out = videos;
        (self.within3, self.within10, self.within30) = (within_3, within_10, within_30);
        self.median = median;
    }
}

// Removes the temporary files of fits that were killed. A Library has one
// fit at a time, and nothing else writes a temporary file in this directory.
fn remove_temporaries(directory: &Path, volume: &Volume) {
    let Ok(entries) = std::fs::read_dir(directory) else {
        return;
    };
    for entry in entries.filter_map(Result::ok) {
        if entry.file_name().to_string_lossy().contains(TEMPORARY_MARK) {
            // One that stays is removed by the next fit.
            let _ = volume.remove_temporary(&entry.path());
        }
    }
}

// Every video under the root with a reading and a label, in the order of the
// bytes of its path. The order decides which videos each tree sees, so the
// same library gives the same model.
fn labels(library: &Library) -> io::Result<Vec<Label>> {
    let mut labels = Vec::new();
    let mut folders = vec![library.root.clone()];
    while let Some(folder) = folders.pop() {
        let entries = match std::fs::read_dir(&folder) {
            Ok(entries) => entries,
            // A folder can leave the volume during the walk. Without the root,
            // the pod has no volume.
            Err(error) if error.kind() == io::ErrorKind::NotFound && folder != library.root => {
                continue;
            }
            Err(error) => return Err(error),
        };
        for entry in entries {
            let entry = entry?;
            if !entry.file_type()?.is_dir() {
                continue;
            }
            if entry.file_name() == LIKEN {
                let videos = read_videos(&folder);
                labels.extend(videos.iter().filter_map(|video| label(library, video)));
            } else {
                folders.push(entry.path());
            }
        }
    }
    labels.sort_by(|a, b| bytes(&a.video).cmp(bytes(&b.video)));
    Ok(labels)
}

fn bytes(path: &Path) -> &[u8] {
    OsStr::as_bytes(path.as_os_str())
}

// The videos of one folder that have a reading. A reading has the name of its
// video, so none is opened here.
fn read_videos(folder: &Path) -> Vec<PathBuf> {
    let Ok(entries) = std::fs::read_dir(folder.join(LIKEN).join("titles")) else {
        return Vec::new();
    };
    entries
        .filter_map(Result::ok)
        .filter(|entry| entry.file_type().is_ok_and(|kind| kind.is_file()))
        .filter_map(|entry| {
            let name = entry.file_name().into_string().ok()?;
            let video = name.strip_suffix(".jsonl")?;
            (!volume::names::is_partial(&name)).then(|| folder.join(video))
        })
        .collect()
}

// The label of one video: where its end titles start by the mark of the best
// provider that has one, and the folder of its film or series. The fit holds
// out a whole series at once, so no model is measured on a series that it was
// fitted on.
fn label(library: &Library, video: &Path) -> Option<Label> {
    let (folder, entry) = volume::liken_folder_for(library.kind, video);
    let ledger = volume::read_ledger(&folder, "marks").ok()?;
    let start = SOURCES.iter().find_map(|source| {
        let mut marks = ledger.marks.iter();
        marks.find_map(|mark| {
            let is_it = mark.path == entry && mark.kind == "credits" && mark.source == *source;
            mark.start.filter(|_| is_it)
        })
    })?;
    let group = volume::title_folder_of(&library.root, library.kind, video)
        .or_else(|| video.parent().map(Path::to_path_buf))?;
    Some(Label {
        video: video.into(),
        start: start as f64 / 1000.0,
        group: group.to_string_lossy().into_owned(),
    })
}

#[cfg(test)]
mod tests {
    use volume::names::Kind;

    use super::*;

    #[test]
    fn the_result_goes_to_the_topic_of_the_library() {
        let library = Library {
            namespace: "house".into(),
            name: "movies".into(),
            kind: Kind::Movies,
            root: "/library".into(),
            job: "movies-titles-fit-1".into(),
            broker: String::new(),
            topics: "liken/library".into(),
        };

        assert_eq!(
            topic(&library),
            "liken/library/libraries/house/movies/titles-fit"
        );
    }
}
