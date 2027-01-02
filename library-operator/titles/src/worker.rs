// The worker of the titles fact: it reads the end of one video, and records
// the attempt in the ledger of its folder. The placement of the end titles
// comes later, from the readings of the whole library.

use std::path::{Path, PathBuf};
use std::time::Duration;

use volume::names::Kind;
use work::decode::{decoder, render_node};
use work::job::length;
use work::limit::Limit;
use work::pass::{Pass, last_line};
use work::words::Words;
use work::worker::{Outcome, Video, Worker};

use crate::Error;
use crate::read::{self, Settings};
use crate::reading;

pub const FACT: &str = "titles";

// How long one read may take. It decodes the window at most, and a 4K film's
// window in software on a slow node is far below this, so the time ends only
// a decode that hangs.
const TIME: Duration = Duration::from_secs(3600);

// How much of the end of a video to read, in seconds. The end titles of a
// film can take 10 minutes, and those of an episode take one or two.
const FILM: f64 = 900.0;
const EPISODE: f64 = 360.0;

// The pass over the video. A test gives its own, because a real one needs
// the models.
pub trait Passes {
    fn read(&self, video: &Path, settings: &Settings, pass: &Pass) -> Result<(), Error>;
}

// The pass of the image, with its models.
pub struct OpenVino {
    pub models: PathBuf,
}

impl Passes for OpenVino {
    fn read(&self, video: &Path, settings: &Settings, pass: &Pass) -> Result<(), Error> {
        let settings = Settings {
            models: self.models.clone(),
            ..settings.clone()
        };
        read::run(video, &settings, pass).map(drop)
    }
}

// Works on one video. A reading of the same file by the same models stays as
// it is.
pub fn work(worker: &Worker, video: &Video, passes: &dyn Passes, devices: &Path) {
    let named = worker.named(&video.path);
    let node = render_node(devices);
    worker.log.line(&format!(
        "reading the end of {named}, {} long, {}",
        length(video.duration),
        decoder(node.as_deref())
    ));
    let words = Words::kept();
    let limit = Limit::of(&worker.ending, TIME);
    let pass = Pass {
        volume: &worker.volume,
        host: &worker.host,
        limit: &limit,
        words: &words,
    };
    let settings = settings(worker.pod.library.kind, node.is_some());
    let Err(error) = passes.read(&video.path, &settings, &pass) else {
        worker.record(video, Outcome::Found, "", |_, _| {});
        return;
    };
    // The error of a read that the stop ended says nothing about the video.
    if worker.stopped() {
        worker.leave(video, reading::path(&video.path, None).parent());
        return;
    }
    worker.log.line(&format!(
        "could not read the end of {named}: {}",
        last_line(&error)
    ));
    words.say(&format!("titles: {error}"));
    worker.record(video, Outcome::Error, &words.reason(), |_, _| {});
}

// Two threads of the CPU run the networks as fast as an Intel GPU does at the
// precision that the detector needs. Plan 96 measures both. Two decode
// threads bound the memory of ffmpeg, which otherwise starts one for each
// core of the node, and each holds its own frames.
fn settings(kind: Kind, hardware: bool) -> Settings {
    Settings {
        models: PathBuf::new(),
        device: "cpu".into(),
        threads: 2,
        cache: None,
        hwaccel: hardware.then(|| "vaapi".into()),
        decode_threads: 2,
        window: if kind == Kind::Series { EPISODE } else { FILM },
        records: None,
    }
}
