//! The marks and the notes of the phases.

use std::fs::{self, File, OpenOptions};
use std::io::{self, BufWriter, Write};
use std::path::{Path, PathBuf};

use super::watch::Watch;
use crate::ending::{Ended, Ending};

const RUNNING: &str = "running";
const DONE: &str = "done";
const FAILED: &str = "failed";

/// The phases volume of one pod.
pub struct Board {
    directory: PathBuf,
    /// The running file of this container. Its lock ends with the file.
    running: Option<File>,
}

/// What a phase left behind when it ended.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PhaseEnd {
    /// Why it failed, or nothing for a phase that finished its work.
    pub failure: Option<String>,
}

impl Board {
    pub fn new(directory: impl Into<PathBuf>) -> Self {
        Board {
            directory: directory.into(),
            running: None,
        }
    }

    /// Returns the board at the directory of `LIBRARY_PHASES`, and none for a program that has no
    /// such volume.
    pub fn of(directory: &str) -> Option<Self> {
        (!directory.is_empty()).then(|| Self::new(directory))
    }

    pub fn directory(&self) -> &Path {
        &self.directory
    }

    /// Takes the lock on the running file of this phase, until `finish` or the end of the
    /// process. The file gets its name only then, so who finds the name finds the lock taken.
    pub fn start(&mut self, phase: &str) -> Result<(), String> {
        let staged = self.staged(&format!("{phase}.{RUNNING}"));
        let file = OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(true)
            .open(&staged)
            .map_err(|error| format!("creating the running file of {phase}: {error}"))?;
        file.lock()
            .map_err(|error| format!("locking the running file of {phase}: {error}"))?;
        fs::rename(&staged, self.path(phase, RUNNING))
            .map_err(|error| format!("naming the running file of {phase}: {error}"))?;
        self.running = Some(file);
        Ok(())
    }

    /// Writes the mark of this phase, with the reason of a failure. The mark comes before the
    /// release of the lock, so nobody finds a free lock and no mark for a phase that ended in
    /// order.
    pub fn finish(&mut self, phase: &str, outcome: Result<(), &str>) -> Result<(), String> {
        let (mark, text) = match outcome {
            Ok(()) => (DONE, ""),
            Err(failure) => (FAILED, failure),
        };
        self.name_whole(&format!("{phase}.{mark}"), |file| {
            file.write_all(text.as_bytes())
        })
        .map_err(|error| format!("writing the mark of {phase}: {error}"))?;
        self.running = None;
        Ok(())
    }

    /// Writes a file for a later phase, which `write` fills. A phase writes its notes before its
    /// mark, and a note gets its name when it is whole.
    pub fn write_note(
        &self,
        name: &str,
        write: impl FnOnce(&mut dyn Write) -> io::Result<()>,
    ) -> Result<(), String> {
        self.name_whole(name, write)
            .map_err(|error| format!("writing the note {name}: {error}"))
    }

    fn name_whole(
        &self,
        name: &str,
        write: impl FnOnce(&mut dyn Write) -> io::Result<()>,
    ) -> io::Result<()> {
        let staged = self.staged(name);
        let mut file = BufWriter::new(File::create(&staged)?);
        write(&mut file)?;
        file.into_inner()?;
        fs::rename(staged, self.note_path(name))
    }

    /// Reads a note, and returns nothing when no phase wrote it.
    pub fn read_note(&self, name: &str) -> Result<Option<Vec<u8>>, String> {
        match fs::read(self.note_path(name)) {
            Ok(note) => Ok(Some(note)),
            Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(None),
            Err(error) => Err(format!("reading the note {name}: {error}")),
        }
    }

    /// The path of a note, for a reader that takes it in parts.
    pub fn note_path(&self, name: &str) -> PathBuf {
        self.directory.join(name)
    }

    fn staged(&self, name: &str) -> PathBuf {
        self.directory.join(format!(".{name}"))
    }

    fn path(&self, phase: &str, suffix: &str) -> PathBuf {
        self.directory.join(format!("{phase}.{suffix}"))
    }

    /// Returns how a phase ended, and nothing while it runs or before it starts.
    pub fn ended(&self, phase: &str) -> Option<PhaseEnd> {
        if let Some(end) = self.mark(phase) {
            return Some(end);
        }
        let running = File::open(self.path(phase, RUNNING)).ok()?;
        running.try_lock_shared().ok()?;
        drop(running);
        // The phase can write its mark and end between the first read and the lock.
        Some(self.mark(phase).unwrap_or_else(|| PhaseEnd {
            failure: Some(format!("the {phase} container ended and wrote no mark")),
        }))
    }

    fn mark(&self, phase: &str) -> Option<PhaseEnd> {
        if self.path(phase, DONE).exists() {
            return Some(PhaseEnd { failure: None });
        }
        let text = fs::read(self.path(phase, FAILED)).ok()?;
        let failure = match String::from_utf8_lossy(&text).trim() {
            "" => format!("the {phase} phase failed"),
            failure => failure.to_string(),
        };
        Some(PhaseEnd {
            failure: Some(failure),
        })
    }

    /// Returns the failures of the phases in their order once all of them ended, and nothing
    /// while one of them runs.
    pub fn all_ended(&self, phases: &[String]) -> Option<Vec<String>> {
        let ends: Option<Vec<_>> = phases.iter().map(|phase| self.ended(phase)).collect();
        Some(ends?.into_iter().filter_map(|end| end.failure).collect())
    }

    /// Follows the changes of the volume. Open the watch before the first read of a mark.
    pub fn watch(&self) -> Result<Watch, String> {
        Watch::of(&self.directory)
            .map_err(|error| format!("watching {}: {error}", self.directory.display()))
    }

    /// Waits until all of the phases ended, and returns the failures in their order.
    pub fn wait_for(&self, phases: &[String], ending: &Ending) -> Result<Vec<String>, String> {
        let watch = self.watch()?;
        loop {
            if let Some(failures) = self.all_ended(phases) {
                return Ok(failures);
            }
            watch.changed(ending).map_err(|Ended| String::from(Ended))?;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::phases::SCAN_PHASE;

    fn boards() -> (tempfile::TempDir, Board, Board) {
        let directory = tempfile::tempdir().unwrap();
        let (one, other) = (Board::new(directory.path()), Board::new(directory.path()));
        (directory, one, other)
    }

    fn names(phases: &[&str]) -> Vec<String> {
        phases.iter().map(ToString::to_string).collect()
    }

    #[test]
    fn a_phase_ends_with_its_mark() {
        let (_directory, mut walk, reader) = boards();
        assert_eq!(reader.ended(SCAN_PHASE), None);
        walk.start(SCAN_PHASE).unwrap();
        assert_eq!(reader.ended(SCAN_PHASE), None);
        walk.finish(SCAN_PHASE, Ok(())).unwrap();
        assert_eq!(reader.ended(SCAN_PHASE), Some(PhaseEnd { failure: None }));
    }

    #[test]
    fn a_failed_phase_says_why() {
        for (text, want) in [
            ("the volume is gone\n", "the volume is gone"),
            (" ", "the art phase failed"),
        ] {
            let (_directory, mut art, reader) = boards();
            art.start("art").unwrap();
            art.finish("art", Err(text)).unwrap();
            assert_eq!(
                reader.ended("art"),
                Some(PhaseEnd {
                    failure: Some(want.to_string())
                })
            );
        }
    }

    #[test]
    fn a_phase_that_was_killed_ends_with_a_failure() {
        let (_directory, mut probe, reader) = boards();
        probe.start("probe").unwrap();
        drop(probe);
        let failure = "the probe container ended and wrote no mark".to_string();
        assert_eq!(
            reader.ended("probe"),
            Some(PhaseEnd {
                failure: Some(failure)
            })
        );
    }

    #[test]
    fn a_wait_ends_with_the_last_phase() {
        let (_directory, mut walk, reader) = boards();
        let (ending, _end) = Ending::by_hand().unwrap();
        let needs = names(&[SCAN_PHASE, "art"]);
        walk.start(SCAN_PHASE).unwrap();
        walk.finish(SCAN_PHASE, Err("no volume")).unwrap();
        assert_eq!(reader.all_ended(&needs), None);
        let mut art = Board::new(reader.directory());
        art.start("art").unwrap();
        let failures = std::thread::scope(|scope| {
            let waiting = scope.spawn(|| reader.wait_for(&needs, &ending));
            art.finish("art", Ok(())).unwrap();
            waiting.join().unwrap()
        });
        assert_eq!(failures, Ok(names(&["no volume"])));
    }

    #[test]
    fn the_end_of_the_program_ends_a_wait() {
        let (_directory, _, reader) = boards();
        let (ending, end) = Ending::by_hand().unwrap();
        drop(end);
        assert_eq!(
            reader.wait_for(&names(&["art"]), &ending),
            Err(Ended.to_string())
        );
    }

    #[test]
    fn a_note_is_whole_or_not_there() {
        let (_directory, writer, reader) = boards();
        assert_eq!(reader.read_note("videos"), Ok(None));
        let broken = writer.write_note("videos", |file| {
            file.write_all(b"half")?;
            Err(io::Error::other("the disk is full"))
        });
        assert_eq!(
            broken,
            Err("writing the note videos: the disk is full".to_string())
        );
        assert_eq!(reader.read_note("videos"), Ok(None));
        writer
            .write_note("videos", |file| file.write_all(b"whole"))
            .unwrap();
        assert_eq!(reader.read_note("videos"), Ok(Some(b"whole".to_vec())));
    }

    #[test]
    fn a_volume_that_is_not_there_is_an_error() {
        let mut board = Board::new("/nowhere");
        let error = board.start("art").unwrap_err();
        assert!(
            error.starts_with("creating the running file of art: "),
            "{error}"
        );
        let error = board.finish("art", Ok(())).unwrap_err();
        assert!(error.starts_with("writing the mark of art: "), "{error}");
        assert!(
            board
                .watch()
                .unwrap_err()
                .starts_with("watching /nowhere: ")
        );
        assert!(Board::of("").is_none());
        assert_eq!(
            Board::of("/phases").unwrap().directory(),
            Path::new("/phases")
        );
    }
}
