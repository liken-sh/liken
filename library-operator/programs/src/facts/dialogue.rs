//! The fact `dialogue`: the words that are spoken in a video, as a text file that a person can
//! search. A video with a subtitle file beside it has its text already, so only that file is read.
//! For any other, the text of a subtitle track goes into a file in `.liken/dialogue`. The index in
//! the video says where each line is, so a film costs a thousand or two small reads.
//!
//! The ledger has an entry for each text, also for one beside the video. So the walk opens no text.

mod answer;
mod read;
#[cfg(test)]
mod tests;
mod video;

use std::io::{self, ErrorKind};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use ::work::limit::Limit;

use super::{FactRun, Work};
use crate::catalog::fact::{Fact, result};
use crate::catalog::titles::AttemptRow;
use crate::language::canonical;
use answer::Answer;
use read::Failed;
use video::Video;

pub const RUNS: &[FactRun] = &[FactRun {
    fact: Fact::Dialogue,
    run,
}];

/// The name of the ledger.
const NAME: &str = "dialogue";

/// The language to look for where nobody states one.
const DEFAULT_LANGUAGE: &str = "en";

/// How long a pass takes before the gap is read again. The probe finishes a new film while this fact
/// reads the others, and the gap then has that film first.
const PASS_TIME: Duration = Duration::from_secs(30);

/// How long one video can take, so a slow volume doesn't keep the Job open. A language that is
/// finished by then keeps its text, and the next day's try has the whole time for the others.
const LONGEST: Duration = Duration::from_secs(5 * 60);

/// Why a video has no answer now.
#[derive(Debug)]
enum Left {
    /// The container ends.
    Stopped,
    /// No folder of the volume takes a text.
    ReadOnly,
    /// The video is gone, or its folder takes no write.
    Video(String),
}

fn run(work: &Arc<Work>) -> Result<(), String> {
    Pass {
        work,
        languages: languages_of(&work.dialogue_languages),
        longest: LONGEST,
    }
    .run()
}

/// The languages to look for, each in its shortest code.
fn languages_of(tags: &[String]) -> Vec<String> {
    let mut languages: Vec<String> = Vec::new();
    for language in tags.iter().map(|tag| canonical(tag)) {
        if !language.is_empty() && !languages.contains(&language) {
            languages.push(language);
        }
    }
    if languages.is_empty() {
        vec![DEFAULT_LANGUAGE.to_owned()]
    } else {
        languages
    }
}

/// One pass over the front of the gap.
struct Pass<'a> {
    work: &'a Work,
    languages: Vec<String>,
    longest: Duration,
}

impl Pass<'_> {
    /// The rows of a title are written once, at the end, because those of an episode need a read of
    /// the whole series.
    fn run(&self) -> Result<(), String> {
        let work = self.work;
        let mut paths = work.gap(Fact::Dialogue)?;
        paths.retain(|path| work.in_scope(path));
        let mut folders: Vec<PathBuf> = Vec::new();
        let (mut read, mut found) = (0, 0);
        let until = work.clock.running() + PASS_TIME;
        for (at, path) in paths.iter().enumerate() {
            if work.ending.came() || work.clock.running() >= until || !work.may_start() {
                break;
            }
            match self.read(path) {
                Ok((folder, result)) => {
                    read += 1;
                    found += usize::from(result == result::FOUND);
                    let title = work.title_folder(&folder);
                    if !folders.contains(&title) {
                        folders.push(title);
                    }
                }
                Err(Left::Stopped) => break,
                Err(Left::ReadOnly) => {
                    work.say("the volume is read-only, so this library gets no dialogue that is not on it already");
                    self.note_unwritten(&paths[at..]);
                    break;
                }
                Err(Left::Video(why)) => {
                    work.say(&format!("left the dialogue of {}: {why}", work.named(path)));
                    self.note_unwritten(std::slice::from_ref(path));
                }
            }
        }
        for folder in &folders {
            work.write_rows(Fact::Dialogue, folder, true);
        }
        if read > 0 {
            work.say(&format!(
                "read the dialogue of {read} videos and found text for {found}"
            ));
        }
        Ok(work.ending.check()?)
    }

    /// Reads one video: the texts that the volume has of it, and then the video itself for each
    /// language without one. A read that fails is an attempt in the ledger.
    fn read(&self, path: &str) -> Result<(PathBuf, &'static str), Left> {
        let work = self.work;
        let mut video = Video::at(work, path)?;
        let mut answer = Answer::to(&self.languages);
        self.start(&mut video)?;
        let failed = match self.held_texts(&video, &mut answer) {
            Ok(missing) if missing.is_empty() => None,
            Ok(missing) => {
                let limit = Limit::of(&work.ending, self.longest);
                self.extract(&video, &missing, &mut answer, &limit).err()
            }
            Err(error) => Some(Failed::Other(error)),
        };
        if work.ending.came() {
            self.withdraw(&video);
            return Err(Left::Stopped);
        }
        if let Some(failed) = &failed {
            work.say(&format!(
                "could not read the dialogue of {}: {failed}",
                work.named(path)
            ));
        }
        let result = self.finish(&video, answer, failed.as_ref())?;
        Ok((video.folder, result))
    }

    /// Writes the attempts of videos that the volume has none of, straight into the catalog, so they
    /// leave the front of the gap for a day. The next walk takes the rows out again.
    fn note_unwritten(&self, paths: &[String]) {
        let at = self.work.now().unix();
        let of_a_path = |path: &String| AttemptRow {
            item: path.clone(),
            fact: NAME.to_owned(),
            at,
            result: result::ERROR.to_owned(),
            ..AttemptRow::default()
        };
        let rows: Vec<AttemptRow> = paths.iter().map(of_a_path).collect();
        if let Err(error) = self.work.write_attempts(&rows) {
            let count = rows.len();
            self.work.say(&format!(
                "could not write the dialogue attempt rows of {count} videos: {error}"
            ));
        }
    }
}

/// A folder that refuses a write refuses the text too, so its video isn't read.
fn refused(error: &volume::Error) -> Left {
    match error {
        volume::Error::Io { source, .. } if source.kind() == ErrorKind::ReadOnlyFilesystem => {
            Left::ReadOnly
        }
        _ => Left::Video(format!("the folder takes no write: {error}")),
    }
}

fn unless_gone(error: io::Error) -> Left {
    match error.kind() {
        ErrorKind::NotFound => Left::Video(error.to_string()),
        _ => Left::Video(format!("the folder takes no write: {error}")),
    }
}
