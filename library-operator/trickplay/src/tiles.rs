//! The sheets of one video: whether it needs new ones, the decode, and the landing.

use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use volume::identity::{earlier_file_at, made_before};
use volume::ledger::{Item, Names};
use work::decode::{DEVICES, decoder, render_node};
use work::job::length;
use work::worker::{Outcome, Video, Worker};

use crate::sheets::{self, Pass};
use crate::tones;

pub const FACT: &str = "trickplay";

/// The provider of sheets that were on the volume before the worker came.
const EXISTING: &str = "existing";

/// What the worker runs, and where it looks for a GPU.
pub struct Tools {
    pub ffmpeg: PathBuf,
    pub devices: PathBuf,
}

impl Tools {
    pub fn of_the_image() -> Self {
        Tools {
            ffmpeg: "ffmpeg".into(),
            devices: DEVICES.into(),
        }
    }
}

/// What the tiles of a video are made from, and what is there now.
#[derive(Default)]
struct Held {
    /// The stream with the most pixels. ffmpeg's own choice also weighs the default flag.
    stream: Option<usize>,
    tones: String,
    /// The second in which the worker made the tiles, when they need the present tones.
    made: Option<i64>,
    /// Whether the last attempt at new tones did not finish.
    unfinished: bool,
}

/// Makes the sheets of one video, and records the attempt.
///
/// Sheets that are on the volume are the answer already, whoever made them. There are two
/// exceptions. Sheets that are older than the file were made from the file that had the path
/// before, so their times are wrong. And sheets of an HDR video that the worker made without the
/// present tones are made once more.
///
/// The latter stay on the volume when the decode doesn't finish, and the video would come back
/// each day for a decode that fails. So their attempt is in the ledger before the decode starts,
/// for a decode that the kernel ends with its container, and a ledger that takes no write gets no
/// decode. The first decode that doesn't finish is an error, and a second in a row counts as no
/// answer, which holds the video back for a long time.
pub fn tile(worker: &Worker, video: &Video, tools: &Tools) {
    let named = worker.named(&video.path);
    let say = |line: String| worker.log.line(&line);
    let directory = sheets::directory(&video.path);
    let earlier = match earlier_file_at(worker.pod.library.kind, &video.path) {
        Ok(earlier) => earlier,
        Err(error) => {
            say(format!(
                "could not read the probe record of {named}: {error}"
            ));
            worker.record(video, Outcome::Error, "", |_, _| {});
            return;
        }
    };
    let held = match held(worker, video, &directory) {
        Ok(held) => held,
        Err(error) => {
            say(format!("could not read the ledgers of {named}: {error}"));
            worker.record(video, Outcome::Error, "", |_, _| {});
            return;
        }
    };
    let replaces = made_before(&directory, earlier);
    if directory.is_dir() && !replaces && held.made.is_none() {
        if remove_map(worker, &directory.join(sheets::FOLDER)) {
            say(format!(
                "removed the trickplay map beside the sheets of {named}"
            ));
        }
        record_existing(worker, video);
        return;
    }
    if replaces {
        say(format!(
            "replacing the trickplay of {named}, which was made from the file its path held before"
        ));
    }
    let retones = held.made.filter(|_| !replaces);
    if retones.is_some() {
        say(format!(
            "replacing the trickplay of {named}, an HDR video, which was made without the current tone mapping"
        ));
        let stands = match held.unfinished {
            true => Outcome::Nothing,
            false => Outcome::Error,
        };
        if !worker.record(video, stands, &unfinished(), |_, _| {}) {
            return;
        }
    }
    let node = render_node(&tools.devices);
    // A decode of a film takes minutes and says nothing else.
    say(format!(
        "tiling {named}, {} long, {}",
        length(video.duration),
        decoder(node.as_deref())
    ));
    let build = Build {
        worker,
        video,
        tools,
        node,
        held: &held,
        directory: &directory,
        // The landing replaces a directory from before this second, and keeps any other.
        earlier: retones.map_or(earlier, |made| made + 1),
    };
    let outcome = build.run();
    let stopped = outcome == Outcome::Error && worker.stopped();
    if retones.is_some() && outcome == Outcome::Error && !stopped {
        return;
    }
    // A stop says nothing about the video, and an attempt would turn away the pod that takes
    // this one's place. The attempt at new tones is in the ledger already, so the stop takes
    // the place of its reason.
    if stopped && retones.is_none() {
        worker.leave(video, None);
        return;
    }
    worker.record(video, outcome, "", |_, attempt| {
        if outcome == Outcome::Found {
            attempt.tone_mapping = tones::VERSION;
        }
    });
}

/// Why an attempt stands at a video whose sheets were due to be made again. It has the version,
/// so new filters start the count of the failures over.
fn unfinished() -> String {
    format!(
        "the tiles were not made again with tone mapping {}",
        tones::VERSION
    )
}

/// Records that the sheets were there. They keep a higher version, which a later release of the
/// worker gave them.
fn record_existing(worker: &Worker, video: &Video) {
    worker.record(video, Outcome::Found, "", |ledger, attempt| {
        ledger.note_item(Item {
            path: video.entry.clone(),
            provider: Names::one(EXISTING),
            ..Item::default()
        });
        attempt.tone_mapping = attempt.tone_mapping.max(tones::VERSION);
    });
}

fn held(worker: &Worker, video: &Video, directory: &Path) -> Result<Held, String> {
    let text = |error: volume::Error| error.to_string();
    let probes = volume::read_ledger(&video.folder, "probe").map_err(text)?;
    let stream = probes
        .probe_at(&video.entry)
        .and_then(|record| record.tile_stream());
    let mut held = Held {
        stream: stream.map(|(number, _)| number),
        tones: stream
            .map(|(_, stream)| tones::filters(stream))
            .unwrap_or_default(),
        ..Held::default()
    };
    if held.tones.is_empty() || !sheets::of_ffmpeg(directory) {
        return Ok(held);
    }
    let ledger = volume::read_ledger(&video.folder, worker.pod.fact).map_err(text)?;
    let last = ledger.attempt_at(&video.entry).cloned().unwrap_or_default();
    if last.tone_mapping >= tones::VERSION {
        return Ok(held);
    }
    held.unfinished = last.reason == unfinished();
    let found = std::fs::metadata(directory).map_err(|error| error.to_string())?;
    held.made = Some(found.mtime());
    Ok(held)
}

/// Removes the map beside the sheets. A removal that the volume refuses changes no attempt,
/// because the sheets are still the answer.
fn remove_map(worker: &Worker, folder: &Path) -> bool {
    let map = folder.join(sheets::MAP);
    if !map.exists() {
        return false;
    }
    match worker.volume.remove_trickplay_map(&map) {
        Ok(()) => true,
        Err(error) => {
            let named = worker.named(&map);
            worker
                .log
                .line(&format!("could not remove {named}: {error}"));
            false
        }
    }
}

/// The decode of one video and the landing of its sheets.
struct Build<'a> {
    worker: &'a Worker,
    video: &'a Video,
    tools: &'a Tools,
    node: Option<PathBuf>,
    held: &'a Held,
    directory: &'a Path,
    earlier: i64,
}

impl Build<'_> {
    /// ffmpeg writes into a tree with a temporary name, and one rename gives it its own, so the
    /// directory that a player reads has every sheet of the video or isn't there. A run that
    /// is killed before the rename leaves the temporary tree, and a later walk removes it.
    fn run(&self) -> Outcome {
        let named = self.worker.named(&self.video.path);
        let volume = &self.worker.volume;
        let staged = match volume.stage_tree(self.directory) {
            Ok(staged) => staged,
            Err(error) => {
                self.say(format!("could not stage the trickplay of {named}: {error}"));
                return Outcome::Error;
            }
        };
        let outcome = self.fill_and_land(&staged, &named);
        if let Err(error) = volume.remove_temporary_tree(&staged) {
            let staged = self.worker.named(&staged);
            self.say(format!("could not clear {staged}: {error}"));
        }
        outcome
    }

    fn fill_and_land(&self, staged: &Path, named: &str) -> Outcome {
        let folder = staged.join(sheets::FOLDER);
        if let Err(error) = self.worker.volume.make_directory(&folder) {
            self.say(format!("could not stage the trickplay of {named}: {error}"));
            return Outcome::Error;
        }
        // A file that ffmpeg refuses in software will be refused tomorrow too, so it has no
        // answer. A decode that something else ended is an error, and it is tried again soon.
        if let Err(failed) = self.decode(&folder, named) {
            self.say(format!("could not tile {named}: {failed}"));
            return match failed {
                Undecoded::Ffmpeg(failed) if failed.refused => Outcome::Nothing,
                _ => Outcome::Error,
            };
        }
        let count = match sheets::count(&folder) {
            Ok(0) => {
                self.say(format!("ffmpeg read no frame of {named}"));
                return Outcome::Nothing;
            }
            Ok(count) => count,
            Err(error) => {
                self.say(format!("could not read the sheets of {named}: {error}"));
                return Outcome::Error;
            }
        };
        let directory = self.worker.named(self.directory);
        match self
            .worker
            .volume
            .replace_earlier_tree(self.directory, self.earlier)
        {
            Ok(true) => self.say(format!("wrote {count} trickplay sheets under {directory}")),
            Ok(false) => {}
            Err(error) => {
                self.say(format!(
                    "could not write {directory}, or clear what it replaced: {error}"
                ));
                // The new sheets can be in place although the old ones are not cleared.
                if !self.directory.is_dir() || made_before(self.directory, self.earlier) {
                    return Outcome::Error;
                }
            }
        }
        Outcome::Found
    }

    /// Decodes on the render node, and in software when there is none or when it fails. The
    /// node decodes only the codecs that its GPU has, so its failure says nothing about the
    /// file. What it wrote has only the start of the video, so the tree is made again.
    fn decode(&self, folder: &Path, named: &str) -> Result<(), Undecoded> {
        let ending = &self.worker.ending;
        let pass = Pass {
            ffmpeg: &self.tools.ffmpeg,
            video: &self.video.path,
            into: folder,
            node: self.node.as_deref(),
            stream: self.held.stream,
            tones: &self.held.tones,
        };
        let failed = match sheets::make(&pass, ending) {
            Ok(()) => return Ok(()),
            Err(failed) if pass.node.is_none() || self.worker.stopped() => {
                return Err(Undecoded::Ffmpeg(failed));
            }
            Err(failed) => failed,
        };
        self.say(format!(
            "the decode of {named} on the render node failed, and runs again with a software decode: {failed}"
        ));
        let volume = &self.worker.volume;
        volume
            .stage_tree(self.directory)
            .and_then(|_| volume.make_directory(folder))
            .map_err(Undecoded::Volume)?;
        sheets::make(&Pass { node: None, ..pass }, ending).map_err(Undecoded::Ffmpeg)
    }

    fn say(&self, line: String) {
        self.worker.log.line(&line);
    }
}

enum Undecoded {
    Ffmpeg(sheets::Failed),
    Volume(volume::Error),
}

impl std::fmt::Display for Undecoded {
    fn fmt(&self, text: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Undecoded::Ffmpeg(failed) => failed.fmt(text),
            Undecoded::Volume(error) => error.fmt(text),
        }
    }
}
