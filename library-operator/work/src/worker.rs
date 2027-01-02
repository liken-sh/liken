//! The work of one pod: whether it works on its video, the attempt that it records, and the
//! rescan that it asks for.

use std::cell::Cell;
use std::path::{Path, PathBuf};
use std::time::Duration;

use container::clock::Clock;
use container::ending::Ending;
use container::environment::Environment;
use container::log::Log;
use container::opaque::opaque_path;
use volume::Volume;
use volume::identity::identity_of;
use volume::ledger::{Attempt, Ledger, Probe};

use crate::bus;
use crate::item::Item;
use crate::job::{Pod, stamp};
use crate::rescan::{self, Failed};

/// What an attempt found.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Outcome {
    Found,
    /// The video itself has no answer, so the fact asks again after a long time.
    Nothing,
    /// The attempt failed, so the fact asks again after a short time.
    Error,
}

impl Outcome {
    pub fn name(self) -> &'static str {
        match self {
            Outcome::Found => "found",
            Outcome::Nothing => "nothing",
            Outcome::Error => "error",
        }
    }
}

/// The video that the pod works on.
#[derive(Clone, Debug)]
pub struct Video {
    pub path: PathBuf,
    /// The folder whose ledger has the video, and its path there.
    pub folder: PathBuf,
    pub entry: String,
    pub size: i64,
    pub duration: Duration,
}

/// How a worker asks for a rescan of a folder. A test gives its own.
type Ask = Box<dyn Fn(&str) -> Result<(), Failed>>;

/// One pod at work.
pub struct Worker {
    pub pod: Pod,
    pub volume: Volume,
    pub log: Log,
    pub ending: Ending,
    pub clock: Clock,
    /// The name of the pod, which the partial files of its tools have.
    pub host: String,
    ask: Ask,
    /// Whether the volume refused the last attempt, as one that is mounted read-only does.
    refused: Cell<bool>,
}

/// Runs the pod of a worker Job: reads its video from the bus and gives it to `work`. An error
/// ends the container with a failure, so the Job runs the index again.
pub fn run(
    environment: &Environment,
    log: &Log,
    ending: &Ending,
    clock: &Clock,
    fact: &'static str,
    work: impl FnOnce(&Worker, &Video),
) -> Result<(), String> {
    let pod = Pod::of(environment, fact)?;
    let item = bus::video(&pod, log, ending)
        .map_err(|error| format!("the {fact} worker failed: {error}"))?;
    let webhook = pod.webhook.clone();
    let worker = Worker::new(
        pod,
        log,
        ending,
        clock,
        environment.text("HOSTNAME"),
        move |folder| rescan::ask(&webhook, folder),
    );
    worker.visit(item, work);
    Ok(())
}

impl Worker {
    pub fn new(
        pod: Pod,
        log: &Log,
        ending: &Ending,
        clock: &Clock,
        host: &str,
        ask: impl Fn(&str) -> Result<(), Failed> + 'static,
    ) -> Self {
        Worker {
            volume: Volume::new(&pod.writer()),
            log: log.with_root(&pod.library.root.to_string_lossy()),
            pod,
            ending: ending.clone(),
            clock: clock.clone(),
            host: host.into(),
            ask: Box::new(ask),
            refused: Cell::new(false),
        }
    }

    /// Works on the video, or passes over it. A video stays in the gap when the broker has no
    /// list any more, and the next list has it again.
    ///
    /// A video that the pod passes over still gets its rescan. Something changed that the
    /// catalog has not read, and the rescan reads it. Its Job also starts the next worker, so a
    /// list of only such videos doesn't hold the others back until the next scheduled walk.
    pub fn visit(&self, item: Option<Item>, work: impl FnOnce(&Worker, &Video)) {
        let Some(item) = item else {
            self.log.line(&format!(
                "the broker holds no video at index {} of the {} list from the job {}, so there is no work",
                self.pod.index, self.pod.fact, self.pod.list
            ));
            return;
        };
        let path = self.pod.library.root.join(&item.path);
        let (folder, entry) = volume::liken_folder_for(self.pod.library.kind, &path);
        let video = Video {
            path,
            folder,
            entry,
            size: item.size,
            duration: item.duration(),
        };
        let title = self.title_folder(&item.path, &video.path);
        if let Some(reason) = self.pass_over(&video) {
            self.log.line(&format!(
                "passed over {}, because {reason}",
                self.named(&video.path)
            ));
            self.rescan(&title);
            return;
        }
        if self.pod.last_try {
            self.hold_on_last_try(&video, &title);
        }
        work(self, &video);
        self.rescan_recorded(&title);
    }

    /// Why the pod leaves the video alone. The list can be hours old.
    ///
    /// A file of another size is another video, and the length in the list is not its own, so
    /// the next walk lists it again. An attempt since the gap was read comes from a worker of an
    /// earlier list, and the time until the next attempt at a video counts from it.
    fn pass_over(&self, video: &Video) -> Option<&'static str> {
        let Ok(found) = std::fs::metadata(&video.path) else {
            return Some("it is not on the volume");
        };
        let listed = Probe {
            size: video.size,
            ..Probe::default()
        };
        if identity_of(&listed, found.len() as i64, 0, || 0).size_changed {
            return Some("its size changed after the walk read it");
        }
        let ledger = volume::read_ledger(&video.folder, self.pod.fact).ok()?;
        ledger
            .attempted_since(&video.entry, self.pod.since)
            .then_some("an attempt after the enrich run answered it")
    }

    /// The last pod of an index records an error before it starts, and asks for the rescan that
    /// reads it. The pods before it ended without an answer, as one does that the kernel kills
    /// for its memory. Without an attempt the video would lead each later list, because the
    /// newest videos come first, and hold the others back. An answer takes the error's place.
    fn hold_on_last_try(&self, video: &Video, title: &str) {
        self.log.line(&format!(
            "the earlier pods of index {} ended with no answer for {}, so an error stands until this one answers",
            self.pod.index,
            self.named(&video.path)
        ));
        self.record(video, Outcome::Error, "", |_, _| {});
        self.rescan_recorded(title);
    }

    /// Writes the attempt, with what `also` changes, in one write of the ledger of the fact.
    /// Returns whether the volume has it. The closure can run more than once, when another
    /// writer was faster.
    pub fn record(
        &self,
        video: &Video,
        outcome: Outcome,
        reason: &str,
        also: impl Fn(&mut Ledger, &mut Attempt),
    ) -> bool {
        let at = stamp(self.clock.now());
        let written =
            self.volume
                .update_ledger(&video.folder, self.pod.fact, |ledger: &mut Ledger| {
                    let held = ledger.attempt_at(&video.entry);
                    let mut attempt = Attempt {
                        path: video.entry.clone(),
                        at,
                        result: outcome.name().into(),
                        reason: reason.into(),
                        // Without new tiles, those on the volume keep the version that they have.
                        tone_mapping: held.map(|held| held.tone_mapping).unwrap_or_default(),
                        ..Attempt::default()
                    };
                    also(ledger, &mut attempt);
                    ledger.note_attempt(attempt);
                });
        self.refused.set(written.is_err());
        if let Err(error) = written {
            self.log.line(&format!(
                "could not record the {} attempt at {}: {error}",
                self.pod.fact,
                self.named(&video.folder.join(&video.entry))
            ));
            return false;
        }
        true
    }

    /// Asks for the rescan that reads the attempt. Without the attempt on the volume, the rescan
    /// would find the same gap and its Job would start the same worker again, without an end.
    fn rescan_recorded(&self, title: &str) {
        if self.refused.get() {
            self.log.line(&format!(
                "asked for no rescan of {}, because its attempt is not on the volume",
                self.named(Path::new(title))
            ));
            return;
        }
        self.rescan(title);
    }

    /// A request that fails is one line, because the next walk reads the folder anyway.
    fn rescan(&self, title: &str) {
        if self.pod.webhook.is_empty() || self.stopped() {
            return;
        }
        let folder = self.named(Path::new(title));
        self.log.line(&match (self.ask)(title) {
            Ok(()) => format!("asked the operator to rescan {folder}"),
            Err(Failed::Refused(answer)) => {
                format!("the operator refused the rescan of {folder}: {answer}")
            }
            Err(Failed::Unanswered(error)) => {
                format!("could not ask for a rescan of {folder}: {error}")
            }
        });
    }

    /// The folder of the title, relative to the root. A path outside every title folder names
    /// itself, and the scan finds the folder of a file.
    fn title_folder(&self, relative: &str, path: &Path) -> String {
        let library = &self.pod.library;
        volume::title_folder_of(&library.root, library.kind, path)
            .and_then(|folder| {
                let folder = folder.strip_prefix(&library.root).ok()?;
                Some(folder.to_string_lossy().into_owned())
            })
            .unwrap_or_else(|| relative.into())
    }

    /// Whether the container was told to stop. The error of a pass is then that of the stop and
    /// says nothing about the video, so the worker records no attempt, and the next pod takes
    /// the video.
    pub fn stopped(&self) -> bool {
        self.ending.came()
    }

    /// Writes the line of a video that the stop interrupted, and removes the partial files that
    /// this pod left in the folder of the records. Those of another pod may still be written.
    pub fn leave(&self, video: &Video, records: Option<&Path>) {
        self.log.line(&format!(
            "stopped in the middle of {}, which stays for the next worker",
            self.named(&video.path)
        ));
        let Some(Ok(entries)) = records.map(std::fs::read_dir) else {
            return;
        };
        let mark = format!(".partial-{}-", self.host);
        for entry in entries.filter_map(Result::ok) {
            if self.host.is_empty() || !entry.file_name().to_string_lossy().contains(&mark) {
                continue;
            }
            if let Err(error) = self.volume.remove_tool_partial(&entry.path(), &self.host) {
                self.log.line(&format!(
                    "could not remove the partial file {}: {error}",
                    self.named(&entry.path())
                ));
            }
        }
    }

    /// A path of the library as a log line has it.
    pub fn named(&self, path: &Path) -> String {
        opaque_path(
            &self.pod.library.root.to_string_lossy(),
            &path.to_string_lossy(),
        )
    }
}

#[cfg(test)]
mod tests;
