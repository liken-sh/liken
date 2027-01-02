//! One run of `titles place`, which reads a list of videos and prints one line of JSON for each.

use std::fs::OpenOptions;
use std::io::{BufWriter, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::process::Command;

use serde::Deserialize;
use work::command;
use work::limit::Limit;
use work::words::Words;

use super::TIME;
use super::rows::{Answer, Answers};
use crate::ending::Ending;

/// The threads that work out the signals of the readings. The container has no limit for its CPU, so
/// this is how much of a node a run takes.
const THREADS: &str = "4";

/// The tool, and a directory where its list of videos can be. The volume is read-only for this Job,
/// and the image has no directory for temporary files.
pub struct Tool {
    pub binary: PathBuf,
    pub scratch: PathBuf,
}

/// Why there are no answers.
#[derive(Debug)]
pub struct Failed {
    /// For the log. What the tool wrote is its last line.
    line: String,
    /// Everything that the tool wrote.
    words: String,
}

impl Failed {
    pub fn other(line: String) -> Self {
        Self {
            line,
            words: String::new(),
        }
    }

    /// For the status of the Library: the words of the tool, or the error where it had none.
    pub fn reason(&self) -> String {
        if self.words.trim().is_empty() {
            return self.line.clone();
        }
        let words = Words::kept();
        words.say(&self.words);
        words.reason()
    }
}

impl std::fmt::Display for Failed {
    fn fmt(&self, text: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        text.write_str(&self.line)
    }
}

/// What the tool prints for one video.
#[derive(Deserialize)]
struct Line {
    video: String,
    /// In seconds, and absent when the reading has no end titles.
    #[serde(default)]
    start: Option<f64>,
    #[serde(default)]
    confidence: f64,
}

impl Tool {
    pub fn of_the_image() -> Self {
        Self {
            binary: "/titles".into(),
            scratch: "/var/cache/titles-place".into(),
        }
    }

    /// Places the videos, which are paths under the root, and answers by the same paths.
    pub fn place(
        &self,
        root: &Path,
        videos: &[&str],
        model: &Path,
        ending: &Ending,
    ) -> Result<Answers, Failed> {
        let list = self.scratch.join("titles-videos.txt");
        write_list(&list, root, videos).map_err(|error| {
            Failed::other(format!("could not write the list of videos: {error}"))
        })?;
        let mut command = Command::new(&self.binary);
        command.arg("place").arg("--videos").arg(&list);
        command
            .arg("--model")
            .arg(model)
            .args(["--threads", THREADS]);
        let output = command::output(&mut command, &Limit::of(ending, TIME))
            .map_err(|error| Failed::other(format!("titles place: {error}")))?;
        if !output.status.success() {
            let last = output.stderr.trim().lines().last().unwrap_or_default();
            return Err(Failed {
                line: format!("titles place: {}: {last}", command::ended(output.status)),
                words: output.stderr,
            });
        }
        answers(&output.stdout, root, videos).map_err(|error| {
            Failed::other(format!(
                "could not read the answer of titles place: {error}"
            ))
        })
    }
}

fn write_list(list: &Path, root: &Path, videos: &[&str]) -> std::io::Result<()> {
    let file = OpenOptions::new()
        .write(true)
        .create(true)
        .truncate(true)
        .mode(0o600)
        .open(list)?;
    let mut file = BufWriter::new(file);
    for video in videos {
        writeln!(file, "{}", root.join(video).display())?;
    }
    file.flush()
}

fn answers(printed: &[u8], root: &Path, videos: &[&str]) -> Result<Answers, serde_json::Error> {
    let mut answers = Answers::new();
    for line in serde_json::Deserializer::from_slice(printed).into_iter::<Line>() {
        let line = line?;
        let video = Path::new(&line.video).strip_prefix(root).ok();
        let Some(path) = video
            .and_then(Path::to_str)
            .filter(|path| videos.contains(path))
        else {
            continue;
        };
        let answer = Answer {
            start: line.start.map(|start| (start * 1000.0).round() as i64),
            confidence: line.confidence,
        };
        answers.insert(path.to_owned(), answer);
    }
    Ok(answers)
}
