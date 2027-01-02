//! What one pass of a tool over a video gets from the program that runs it.

use std::fmt::Display;
use std::fs::File;
use std::hash::{BuildHasher, RandomState};
use std::io::{self, BufWriter, Write};
use std::path::{Path, PathBuf};

use volume::Volume;

use crate::limit::Limit;
use crate::words::Words;

/// The door to the volume, the limit, and the place for what the pass says.
pub struct Pass<'a> {
    pub volume: &'a Volume,
    /// The name of the pod, which a partial file has.
    pub host: &'a str,
    pub limit: &'a Limit,
    pub words: &'a Words,
}

/// Any error of a pass.
pub type Error = Box<dyn std::error::Error>;

impl Pass<'_> {
    pub fn say(&self, line: &str) {
        self.words.say(line);
    }

    /// Writes a large file line by line. It has the name of a partial file until `write` has
    /// returned, so no reader takes the start of one for the whole. Its name has the name of its
    /// pod and a random number. The pods of one index have the same name, and a process has the
    /// same number in each, so without it a pod could write into the file of the one before.
    pub fn write_lines<T>(
        &self,
        target: &Path,
        write: impl FnOnce(&mut BufWriter<File>) -> Result<T, Error>,
    ) -> Result<T, Error> {
        let folder = target.parent().ok_or("the file has no folder")?;
        self.volume.make_directory(folder)?;
        let partial = volume::names::partial(target, self.host, random());
        let written = self.fill(&partial, write).and_then(|done| {
            match self.volume.land_partial(&partial, target) {
                Ok(()) => Ok(done),
                Err(error) => Err(error.into()),
            }
        });
        if written.is_err() {
            // The error of the pass says more than one of the removal would, and a walk removes
            // a partial file that is left.
            let _ = self.volume.remove_tool_partial(&partial, self.host);
        }
        written
    }

    fn fill<T>(
        &self,
        partial: &PathBuf,
        write: impl FnOnce(&mut BufWriter<File>) -> Result<T, Error>,
    ) -> Result<T, Error> {
        let mut file = BufWriter::new(File::create(partial)?);
        let done = write(&mut file)?;
        file.flush()?;
        Ok(done)
    }
}

/// A number that the next process doesn't have: the keys of a hasher come from the kernel.
fn random() -> u32 {
    RandomState::new().hash_one(()) as u32
}

/// The last line of an error, for a log. What ffmpeg says can come before it.
pub fn last_line(error: &impl Display) -> String {
    let text = error.to_string();
    text.trim().lines().last().unwrap_or_default().to_string()
}

/// Writes one value as a line of JSON.
pub fn json_line(out: &mut impl Write, value: &impl serde::Serialize) -> io::Result<()> {
    serde_json::to_writer(&mut *out, value)?;
    out.write_all(b"\n")
}

#[cfg(test)]
mod tests {
    use super::*;
    use container::ending::Ending;
    use std::fs;

    fn with_pass(work: impl FnOnce(&Pass, &Path)) {
        let folder = tempfile::tempdir().unwrap();
        let (ending, _end_now) = Ending::by_hand().unwrap();
        let pass = Pass {
            volume: &Volume::new("movies-titles-1"),
            host: "a1",
            limit: &Limit::until_the_end(&ending),
            words: &Words::kept(),
        };
        work(&pass, folder.path());
    }

    fn names(folder: &Path) -> Vec<String> {
        let entries = fs::read_dir(folder.join(".liken/titles")).unwrap();
        entries
            .map(|entry| entry.unwrap().file_name().into_string().unwrap())
            .collect()
    }

    #[test]
    fn a_file_gets_its_name_when_every_line_is_there() {
        with_pass(|pass, folder| {
            let target = folder.join(".liken/titles/film.mkv.jsonl");
            let lines = pass.write_lines(&target, |out| {
                json_line(out, &1)?;
                json_line(out, &"two")?;
                assert!(!target.exists());
                Ok(2)
            });
            assert_eq!(lines.unwrap(), 2);
            assert_eq!(fs::read_to_string(&target).unwrap(), "1\n\"two\"\n");
            assert_eq!(names(folder), ["film.mkv.jsonl"]);
        });
    }

    #[test]
    fn a_pass_that_fails_keeps_the_earlier_file_and_leaves_no_part() {
        with_pass(|pass, folder| {
            let target = folder.join(".liken/titles/film.mkv.jsonl");
            fs::create_dir_all(target.parent().unwrap()).unwrap();
            fs::write(&target, "earlier").unwrap();
            let failed = pass.write_lines(&target, |out| -> Result<(), Error> {
                json_line(out, &1)?;
                Err("the video ended".into())
            });
            assert_eq!(failed.unwrap_err().to_string(), "the video ended");
            assert_eq!(fs::read_to_string(&target).unwrap(), "earlier");
            assert_eq!(names(folder), ["film.mkv.jsonl"]);
        });
    }

    #[test]
    fn two_pods_of_one_index_write_to_partial_files_of_their_own() {
        with_pass(|pass, folder| {
            let target = folder.join(".liken/titles/film.mkv.jsonl");
            let partial = |_: &mut _| Ok(names(folder));
            let first = pass.write_lines(&target, partial).unwrap();
            fs::remove_file(&target).unwrap();
            let second = pass.write_lines(&target, partial).unwrap();
            assert!(volume::names::is_partial(&first[0]), "{first:?}");
            assert!(first[0].starts_with("film.mkv.jsonl.partial-a1-"));
            assert_ne!(first, second);
        });
    }

    #[test]
    fn a_log_gets_the_last_line_of_an_error() {
        assert_eq!(
            last_line(&"Duplicate element\nEnd of file\n"),
            "End of file"
        );
        assert_eq!(last_line(&""), "");
    }
}
