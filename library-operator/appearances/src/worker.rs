// The worker of the appearances fact: both passes over one video, and the
// answer in the ledger of its folder.

use std::fs::File;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::time::Duration;

use serde::Deserialize;
use volume::ledger;
use work::decode::{decoder, render_node};
use work::job::{counted, length};
use work::limit::Limit;
use work::pass::{Pass, last_line};
use work::words::Words;
use work::worker::{Outcome, Video, Worker};

use crate::detect::{self, Settings, record_path};
use crate::faceless;
use crate::matcher::{self, Rule};
use crate::matches::{self, Unmatched};
use crate::models;
use crate::record::{self, Model};
use crate::runtime::Error;
use crate::summary::Summary;

pub const FACT: &str = "appearances";

// How long each pass may take. detect decodes every frame of a film, and a
// 4K film on a slow node without a GPU takes about 4 hours. match compares
// vectors for some seconds. So each time ends only a pass that hangs.
const DETECT_TIME: Duration = Duration::from_secs(6 * 3600);
const MATCH_TIME: Duration = Duration::from_secs(15 * 60);

// Where the GPU's compiled kernels stay between two pods of a node.
const CACHE: &str = "/var/cache/appearances";

// The two passes. A test gives its own, because a real one needs the models.
pub trait Passes {
    fn detect(&self, video: &Path, settings: &Settings, pass: &Pass) -> Result<(), Error>;
    fn matched(&self, folder: &Path, credits: &Path, pass: &Pass) -> Result<Summary, Error>;
}

// The passes of the image, with its models.
pub struct OpenVino {
    pub models: PathBuf,
}

impl Passes for OpenVino {
    fn detect(&self, video: &Path, settings: &Settings, pass: &Pass) -> Result<(), Error> {
        detect::run(video, settings, pass).map(drop)
    }

    // The match runs on the CPU. It embeds a few dozen headshots in about a
    // second there, and a GPU would compile its kernels first.
    fn matched(&self, folder: &Path, credits: &Path, pass: &Pass) -> Result<Summary, Error> {
        let rule = Rule {
            threshold: matcher::THRESHOLD,
            margin: matcher::MARGIN,
        };
        matches::run(folder, Some(credits), &self.models, "cpu", 1, rule, pass)
    }
}

// Why there is no answer: what the ledger gets, and the error that the log
// gets.
struct Failed {
    reason: String,
    error: String,
}

impl Failed {
    fn of(error: impl ToString) -> Self {
        let error = error.to_string();
        Failed {
            reason: error.clone(),
            error,
        }
    }
}

// Works on one video. detect runs unless the record of this file is on the
// volume already, and then match runs on the folder of the file. The answer
// and the attempt go into the ledger in one write. An attempt that failed
// leaves the answer of an earlier one, because the ledger says what the fact
// last found.
pub fn work(worker: &Worker, video: &Video, passes: &dyn Passes, models: &Path, devices: &Path) {
    let run = Run {
        worker,
        video,
        passes,
        models,
        node: render_node(devices),
        named: worker.named(&video.path),
    };
    match run.answer() {
        Ok(answer) => {
            worker.record(video, Outcome::Found, "", |ledger, _| {
                ledger.note_appearances(answer.clone());
            });
        }
        // The error of a pass that the stop ended says nothing about the
        // video.
        Err(_) if worker.stopped() => {
            worker.leave(video, record_path(&video.path).parent());
        }
        Err(failed) => {
            worker.record(video, Outcome::Error, &failed.reason, |_, _| {});
        }
    }
}

struct Run<'a> {
    worker: &'a Worker,
    video: &'a Video,
    passes: &'a dyn Passes,
    models: &'a Path,
    node: Option<PathBuf>,
    named: String,
}

impl Run<'_> {
    fn answer(&self) -> Result<ledger::Appearances, Failed> {
        let (path, named) = (&self.video.path, &self.named);
        if current(path, self.video.size, self.models) {
            self.say(format!("reading the faces found before in {named}"));
        } else {
            self.detect().map_err(|failed| {
                self.fail(format!("could not find the faces in {named}"), failed)
            })?;
        }
        let folder = path.parent().unwrap_or(Path::new("/"));
        let summary = self
            .pass(MATCH_TIME, |pass| {
                self.passes.matched(folder, &self.credits(), pass)
            })
            .map_err(|failed| self.fail(format!("could not match the faces of {named}"), failed))?;
        let mut answer = answer(&summary, self.video).map_err(|error| {
            self.fail(
                format!("could not read the match of {named}"),
                Failed::of(error),
            )
        })?;
        let end = faceless::end(&record_path(path)).map_err(|error| {
            self.fail(
                format!("could not read the faceless end of {named}"),
                Failed::of(error),
            )
        })?;
        answer.faceless = Some(end);
        let people = match answer.people {
            1 => "1 person".to_string(),
            people => format!("{people} people"),
        };
        self.say(format!(
            "named {} of {people} in {named}, and {} of the {} credited actors cannot be matched",
            counted((answer.named.headshot + answer.named.film) as usize, "face"),
            answer.unmatched.len(),
            answer.gallery.len(),
        ));
        Ok(answer)
    }

    // Finds the faces, on the render node where the pod has one. VA-API
    // decodes only the codecs that the GPU has, and the frames stay on the
    // GPU for the scale, so ffmpeg can't change to software by itself. The
    // decode on the GPU ends at its first error, so a second pass in
    // software costs little more than one.
    fn detect(&self) -> Result<(), Failed> {
        let named = &self.named;
        self.say(format!(
            "finding faces in {named}, {} long, {}",
            length(self.video.duration),
            decoder(self.node.as_deref())
        ));
        let once = |hardware| {
            let settings = self.settings(hardware);
            self.pass(DETECT_TIME, |pass| {
                self.passes.detect(&self.video.path, &settings, pass)
            })
        };
        let hardware = self.node.is_some();
        match once(hardware) {
            Err(failed) if hardware && !self.worker.stopped() => {
                self.say(format!(
                    "the detect pass on {named} failed with the render node's decoder, and runs again with a software decode: {}",
                    failed.error
                ));
                once(false)
            }
            done => done,
        }
    }

    // Two decode threads bound the memory of ffmpeg, which otherwise starts
    // one for each core of the node, and each holds its own frames.
    fn settings(&self, hardware: bool) -> Settings {
        Settings {
            models: self.models.into(),
            device: "auto".into(),
            threads: 1,
            cache: self.node.as_ref().map(|_| CACHE.into()),
            decode_width: detect::WIDTH,
            detect_width: detect::WIDTH,
            hwaccel: hardware.then(|| "vaapi".into()),
            decode_threads: 2,
        }
    }

    // Runs one pass. The ledger gets everything that the pass said, and its
    // error last.
    fn pass<T>(
        &self,
        time: Duration,
        pass: impl FnOnce(&Pass) -> Result<T, Error>,
    ) -> Result<T, Failed> {
        let words = Words::kept();
        let limit = Limit::of(&self.worker.ending, time);
        pass(&Pass {
            volume: &self.worker.volume,
            host: &self.worker.host,
            limit: &limit,
            words: &words,
        })
        .map_err(|error| {
            words.say(&format!("appearances: {error}"));
            Failed {
                reason: words.reason(),
                error: last_line(&error),
            }
        })
    }

    // The credits of the title. Those of an episode are in the folder of the
    // series, which is where the credits fact writes.
    fn credits(&self) -> PathBuf {
        let library = &self.worker.pod.library;
        let path = &self.video.path;
        volume::title_folder_of(&library.root, library.kind, path)
            .unwrap_or_else(|| path.parent().unwrap_or(path).into())
            .join(volume::names::LIKEN)
            .join("credits.yaml")
    }

    fn fail(&self, what: String, failed: Failed) -> Failed {
        self.say(format!("{what}: {}", failed.error));
        failed
    }

    fn say(&self, line: String) {
        self.worker.log.line(&line);
    }
}

// Whether the record on the volume is of this file and these models, so that
// the decode can be left out. The size says that the faces came from this
// file, and the hashes say that its vectors compare with those of a headshot.
fn current(video: &Path, size: i64, models: &Path) -> bool {
    #[derive(Deserialize)]
    struct Header {
        format: String,
        size: i64,
        detector: Model,
        embedder: Model,
    }
    let Ok(file) = File::open(record_path(video)) else {
        return false;
    };
    let mut line = String::new();
    if BufReader::new(file).read_line(&mut line).is_err() {
        return false;
    }
    let held = |model: &Model| models::find(models, &model.name).is_ok_and(|f| f.model == *model);
    serde_json::from_str::<Header>(&line).is_ok_and(|header| {
        header.format == record::FORMAT
            && header.size == size
            && held(&header.detector)
            && held(&header.embedder)
    })
}

// The ledger's entry of one file. A summary without the file, or of a file of
// another size, has no answer for the file on the volume.
fn answer(summary: &Summary, video: &Video) -> Result<ledger::Appearances, String> {
    let name = video.path.file_name().unwrap_or_default().to_string_lossy();
    let file = summary
        .files
        .get(&*name)
        .ok_or("the match named no detections record of the file")?;
    if file.size as i64 != video.size {
        return Err(format!(
            "the match read a detections record of another size, {} bytes against {}",
            file.size, video.size
        ));
    }
    let inputs = &summary.inputs;
    let gallery = inputs.gallery.iter().map(|person| ledger::GalleryPerson {
        contributor: person.contributor.clone(),
        name: person.name.clone(),
        headshot: person.headshot.name().into(),
        sha256: person.sha256.clone().unwrap_or_default(),
    });
    let unmatched = |person: &Unmatched| ledger::GalleryPerson {
        contributor: person.contributor.clone(),
        name: person.name.clone(),
        headshot: person.headshot.name().into(),
        sha256: String::new(),
    };
    Ok(ledger::Appearances {
        path: video.entry.clone(),
        size: video.size,
        embedder: ledger::Model {
            name: inputs.embedder.name.clone(),
            sha256: inputs.embedder.sha256.clone(),
        },
        threshold: inputs.threshold,
        margin: inputs.margin,
        gallery: gallery.collect(),
        unmatched: inputs.unmatched.iter().map(unmatched).collect(),
        named: ledger::Named {
            headshot: file.named.headshot as i64,
            film: file.named.film as i64,
        },
        people: file.people as i64,
        faceless: None,
    })
}
