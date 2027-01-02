// The worker of the titles fact: it reads the end of one video, and records
// the attempt in the ledger of its folder. The placement of the end titles
// comes later, from the readings of the whole library.

use std::ffi::OsStr;
use std::path::Path;
use std::time::Duration;

use volume::names::Kind;
use work::decode::{decoder, render_node};
use work::job::length;
use work::limit::Limit;
use work::tool::Tool;
use work::worker::{Outcome, Video, Worker};

use crate::reading;

pub const FACT: &str = "titles";

// How long one read may take. It decodes the window at most, and a 4K film's
// window in software on a slow node is far below this, so the time ends only
// a decode that hangs.
const TIME: Duration = Duration::from_secs(3600);

// How much of the end of a video to read, in seconds. The end titles of a
// film can take 10 minutes, and those of an episode take one or two.
const FILM: &str = "900";
const EPISODE: &str = "360";

// Works on one video. The read is a process of its own that holds the models,
// so one that hangs or crashes in OpenVINO ends with a recorded error. A
// reading of the same file by the same models stays as it is.
pub fn work(worker: &Worker, video: &Video, tool: &Tool, devices: &Path) {
    let named = worker.named(&video.path);
    let node = render_node(devices);
    worker.log.line(&format!(
        "reading the end of {named}, {} long, {}",
        length(video.duration),
        decoder(node.as_deref())
    ));
    let arguments = arguments(worker.pod.library.kind, node.is_some(), &video.path);
    let limit = Limit::of(&worker.ending, TIME);
    let Err(failed) = tool.run("read", arguments, &limit) else {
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
        failed.error
    ));
    worker.record(video, Outcome::Error, &failed.reason, |_, _| {});
}

// Two threads of the CPU run the networks as fast as an Intel GPU does at the
// precision that the detector needs. Plan 96 measures both. Two decode
// threads bound the memory of ffmpeg, which otherwise starts one for each
// core of the node, and each holds its own frames.
fn arguments(kind: Kind, hardware: bool, video: &Path) -> Vec<&OsStr> {
    let window = if kind == Kind::Series { EPISODE } else { FILM };
    let mut arguments = vec![
        "--window",
        window,
        "--threads",
        "2",
        "--decode-threads",
        "2",
    ];
    if hardware {
        arguments.extend(["--hwaccel", "vaapi"]);
    }
    let mut arguments: Vec<_> = arguments.into_iter().map(OsStr::new).collect();
    arguments.push(video.as_os_str());
    arguments
}
