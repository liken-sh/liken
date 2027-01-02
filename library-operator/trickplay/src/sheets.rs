//! The layout of the sheets, and the pass of ffmpeg that makes them.
//!
//! The layout is Jellyfin's: `<video>.trickplay/<width> - <columns>x<rows>/<number>.jpg`, with
//! the sheets numbered from 0. A player reads the geometry from the name of the folder, and the
//! interval is Jellyfin's own, so the folder has the sheets and nothing else.
//! <https://jellyfin.org/docs/general/server/media/trickplay-images/>

use std::ffi::OsString;
use std::fmt;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use work::command::{self, ended};
use work::limit::Limit;

/// The folder in the directory of a video. It states the width of a tile and the grid.
pub const FOLDER: &str = "320 - 10x10";

/// The name that a player's map of the sheets has. Jellyfin refuses a folder that holds one.
pub const MAP: &str = "tiles.vtt";

/// How many threads decode a video, in software and on a GPU. ffmpeg starts one for each core of
/// the node when nothing says how many, and each holds frames: a 4K HEVC film took 990 MiB with
/// 16 threads, above the limit of the container, and at most 696 MiB with four.
const THREADS: &str = "4";

/// How long one pass may take, which is longer than the longest film. It ends only a decode that
/// hangs.
const TIME: Duration = Duration::from_secs(3600);

/// The directory of a video's sheets: the name of the file with another extension.
pub fn directory(video: &Path) -> PathBuf {
    video.with_extension("trickplay")
}

/// What ffmpeg decodes, and how.
pub struct Pass<'a> {
    pub ffmpeg: &'a Path,
    pub video: &'a Path,
    /// The folder that the sheets go into.
    pub into: &'a Path,
    /// The render node that decodes, and none for a decode in software.
    pub node: Option<&'a Path>,
    /// The number of the stream in the file, and none where no probe has read the file.
    pub stream: Option<usize>,
    /// The filters of `tones`, and nothing for a stream that needs none.
    pub tones: &'a str,
}

/// Why a pass made no sheets.
pub struct Failed {
    /// ffmpeg itself ended with an error, which is what it does for a file that it can't decode.
    /// A pass that a signal ended says nothing about the file.
    pub refused: bool,
    message: String,
}

impl fmt::Display for Failed {
    fn fmt(&self, text: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(text, "ffmpeg: {}", self.message)
    }
}

/// Runs the one pass over a video. ffmpeg writes each sheet to its own file as it goes, so the
/// frames of a title are never in memory together.
pub fn make(pass: &Pass<'_>, ending: &container::ending::Ending) -> Result<(), Failed> {
    let output = command::output(
        Command::new(pass.ffmpeg).args(arguments(pass)),
        &Limit::of(ending, TIME),
    )
    .map_err(|error| Failed {
        refused: false,
        message: error.to_string(),
    })?;
    if output.status.success() {
        return Ok(());
    }
    Err(Failed {
        refused: output.status.code().is_some(),
        message: format!("{}: {}", ended(output.status), output.stderr.trim()),
    })
}

fn arguments(pass: &Pass<'_>) -> Vec<OsString> {
    let mut all: Vec<OsString> = ["-nostdin", "-loglevel", "error", "-threads", THREADS]
        .map(OsString::from)
        .into();
    // ffmpeg decodes on the node and copies the frames, so the filters and the JPEG encoder
    // run on the CPU. It doesn't change to software for every codec that the GPU lacks: it
    // takes the AV1 decoder that only drives a GPU, and each frame fails on a GPU without AV1.
    // -xerror ends the pass at the first such frame, and the next pass decodes in software. A
    // decode in software goes on after a damaged frame, as a player does.
    if let Some(node) = pass.node {
        all.extend(["-xerror", "-hwaccel", "vaapi", "-hwaccel_device"].map(OsString::from));
        all.push(node.into());
    }
    all.extend(["-i".into(), pass.video.into()]);
    if let Some(stream) = pass.stream {
        all.extend(["-map".into(), format!("0:{stream}").into()]);
    }
    all.extend(["-an", "-sn", "-dn", "-vf"].map(OsString::from));
    all.push(filters(pass.tones).into());
    all.extend(["-qscale:v", "4", "-start_number", "0", "-f", "image2"].map(OsString::from));
    // ffmpeg reads the whole path as a pattern, so a percent sign of a title's folder is
    // written twice to stand for itself.
    let into = pass.into.to_string_lossy().replace('%', "%%");
    all.push(format!("{into}/%d.jpg").into());
    all
}

/// One frame of each interval, scaled to a tile with an even height, then the tones, and then
/// the grid.
fn filters(tones: &str) -> String {
    let comma = if tones.is_empty() { "" } else { "," };
    format!("fps=1/10,scale=320:-2{comma}{tones},tile=10x10")
}

/// How many sheets a folder has. A name that is no number is no sheet.
pub fn count(folder: &Path) -> io::Result<usize> {
    let mut sheets = 0;
    for entry in std::fs::read_dir(folder)? {
        let entry = entry?;
        let number = entry
            .file_name()
            .to_str()
            .and_then(|name| name.strip_suffix(".jpg"))
            .is_some_and(|name| name.parse::<i64>().is_ok());
        sheets += usize::from(number && !entry.file_type()?.is_dir());
    }
    Ok(sheets)
}

/// Whether the worker can replace the sheets of a directory: it has the worker's folder and
/// nothing else, and ffmpeg wrote the first sheet.
///
/// Another program can keep a second width beside the folder, and a new directory would take its
/// place too. ffmpeg's JPEG encoder writes the name of its library, Lavc, at the start of each
/// file, and Jellyfin's doesn't, so Jellyfin's sheets stay. The ledger can't tell them apart,
/// because it records only that there were sheets.
pub fn of_ffmpeg(directory: &Path) -> bool {
    let only_the_folder = std::fs::read_dir(directory).is_ok_and(|entries| {
        let names: Vec<_> = entries
            .map(|entry| entry.map(|entry| entry.file_name()))
            .collect();
        matches!(&names[..], [Ok(name)] if name == FOLDER)
    });
    let Ok(sheet) = std::fs::File::open(directory.join(FOLDER).join("0.jpg")) else {
        return false;
    };
    let mut head = Vec::new();
    only_the_folder
        && sheet.take(256).read_to_end(&mut head).is_ok()
        && head.windows(4).any(|bytes| bytes == b"Lavc")
}
