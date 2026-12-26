//! A file of JSON lines that another thread than the audio's writes beside
//! the audio.
//!
//! The lines since the last sync stay in memory. So after a full disk, or a
//! sync that failed, the next one has them again. When many are waiting, the
//! journal syncs by itself.

use std::fs::{File, OpenOptions};
use std::io::{self, BufRead, BufReader};
use std::os::unix::fs::FileExt;
use std::path::{Path, PathBuf};

use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::volume::sync_directory;

/// The most that waits in memory for a disk that takes nothing, in bytes.
/// It's enough for tens of thousands of notes.
const MOST_WAITING_BYTES: usize = 4 * 1024 * 1024;

pub struct Journal {
    path: PathBuf,
    file: Option<File>,
    /// The part of the file that the storage has.
    synced: u64,
    /// The lines after that part.
    waiting: Vec<u8>,
    /// How much of `waiting` the file has.
    written: usize,
    most_waiting: usize,
    /// The last sync failed.
    is_failing: bool,
}

impl Journal {
    /// Touches nothing until the first [`write`](Self::write).
    pub fn new(path: PathBuf) -> Self {
        Self {
            path,
            file: None,
            synced: 0,
            waiting: Vec::new(),
            written: 0,
            most_waiting: MOST_WAITING_BYTES,
            is_failing: false,
        }
    }

    #[cfg(test)]
    pub fn limit(&mut self, bytes: usize) {
        self.most_waiting = bytes;
    }

    /// Whether the last sync failed. The caller decides when to try again.
    pub fn is_failing(&self) -> bool {
        self.is_failing
    }

    /// Adds a line. Returns false when too much is waiting already, and the
    /// line is then lost. That happens only while the storage takes nothing,
    /// because half of the space is enough for a sync.
    pub fn push(&mut self, line: &impl Serialize) -> bool {
        let Ok(line) = serde_json::to_vec(line) else {
            return false;
        };
        let is_filling = |waiting: usize| waiting + line.len() >= self.most_waiting / 2;
        if is_filling(self.waiting.len()) && !self.waiting.is_empty() && !self.is_failing {
            // The error stays in `is_failing`.
            let _ = self.sync();
        }
        if self.waiting.len() + line.len() >= self.most_waiting {
            return false;
        }
        self.waiting.extend(line);
        self.waiting.push(b'\n');
        true
    }

    /// Gives the lines to the kernel, so they survive the end of this
    /// process.
    pub fn write(&mut self) -> io::Result<()> {
        if self.written == self.waiting.len() {
            return Ok(());
        }
        let file = match &self.file {
            Some(file) => file,
            None => {
                let (file, length) = open(&self.path)?;
                self.synced = length;
                self.file.insert(file)
            }
        };
        let offset = self.synced + self.written as u64;
        if let Err(error) = file.write_all_at(&self.waiting[self.written..], offset) {
            // An error here changes nothing: the next write goes to the same
            // offset, and a restart removes a line that was cut.
            let _ = file.set_len(offset);
            return Err(error);
        }
        self.written = self.waiting.len();
        Ok(())
    }

    /// Returns when the storage has every line.
    pub fn sync(&mut self) -> io::Result<()> {
        let synced = self.sync_waiting();
        self.is_failing = synced.is_err();
        synced
    }

    fn sync_waiting(&mut self) -> io::Result<()> {
        self.write()?;
        let Some(file) = self.file.as_ref().filter(|_| self.written > 0) else {
            return Ok(());
        };
        if let Err(error) = file.sync_data() {
            // Linux marks the pages that it couldn't write as clean, so the
            // next sync would succeed without them.
            let _ = file.set_len(self.synced);
            self.written = 0;
            return Err(error);
        }
        self.synced += self.written as u64;
        self.waiting.clear();
        self.written = 0;
        Ok(())
    }
}

/// Opens the file, removes a last line that a crash cut short, and returns
/// the length.
fn open(path: &Path) -> io::Result<(File, u64)> {
    let mut options = OpenOptions::new();
    options.read(true).write(true).create(true).truncate(false);
    let file = options.open(path)?;
    let mut end = file.metadata()?.len();
    let mut chunk = [0; 4096];
    let whole = loop {
        let start = end.saturating_sub(chunk.len() as u64);
        let part = &mut chunk[..(end - start) as usize];
        file.read_exact_at(part, start)?;
        if let Some(last) = part.iter().rposition(|byte| *byte == b'\n') {
            break start + last as u64 + 1;
        }
        if start == 0 {
            break 0;
        }
        end = start;
    };
    file.set_len(whole)?;
    if let Some(directory) = path.parent() {
        sync_directory(directory)?;
    }
    Ok((file, whole))
}

/// Reads every line of a journal, and returns how many it couldn't read. A
/// power loss can leave zeros in place of a line. A journal that doesn't
/// exist has no lines.
pub fn read<L: DeserializeOwned>(path: &Path, mut take: impl FnMut(L)) -> io::Result<u64> {
    let file = match File::open(path) {
        Ok(file) => file,
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(0),
        Err(error) => return Err(error),
    };
    let mut lines = BufReader::new(file);
    let mut line = Vec::new();
    let mut unreadable = 0;
    while lines.read_until(b'\n', &mut line)? > 0 {
        match serde_json::from_slice(&line) {
            Ok(read) if line.ends_with(b"\n") => take(read),
            _ => unreadable += 1,
        }
        line.clear();
    }
    Ok(unreadable)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    fn lines(path: &Path) -> (Vec<u32>, u64) {
        let mut all = Vec::new();
        let unreadable = read(path, |line| all.push(line)).unwrap();
        (all, unreadable)
    }

    #[test]
    fn a_later_process_goes_on_after_the_last_whole_line() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("notes.jsonl");
        assert_eq!(lines(&path), (vec![], 0));
        // The cut line is longer than one read of the end.
        for torn in ["", "3", &"3".repeat(5000)] {
            fs::write(&path, format!("1\n2\n{torn}")).unwrap();
            let mut journal = Journal::new(path.clone());
            assert!(journal.push(&4));
            journal.write().unwrap();
            assert!(journal.push(&5));
            journal.sync().unwrap();
            assert_eq!(lines(&path), (vec![1, 2, 4, 5], 0));
        }
    }

    #[test]
    fn lines_that_a_crash_left_unreadable_are_counted_and_the_rest_is_read() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("notes.jsonl");
        fs::write(&path, b"1\n\0\0\0\n2\n\xFF\n3").unwrap();
        assert_eq!(lines(&path), (vec![1, 2], 3));
    }

    #[test]
    fn lines_wait_while_the_file_cannot_be_written_and_then_they_are_all_there() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("session").join("notes.jsonl");
        let mut journal = Journal::new(path.clone());
        journal.limit(6);
        assert!(journal.push(&1));
        assert!(journal.write().is_err());
        assert!(journal.push(&2));
        assert!(journal.sync().is_err());
        assert!(!journal.push(&345), "the memory is full");
        fs::create_dir(path.parent().unwrap()).unwrap();
        journal.sync().unwrap();
        assert!(journal.push(&3));
        journal.sync().unwrap();
        assert_eq!(lines(&path), (vec![1, 2, 3], 0));
    }

    #[test]
    fn a_full_disk_leaves_the_file_as_it_was() {
        let mut journal = Journal::new("/dev/full".into());
        journal.file = Some(OpenOptions::new().write(true).open("/dev/full").unwrap());
        assert!(journal.push(&1));
        let error = journal.sync().unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::StorageFull);
        assert_eq!((journal.written, journal.waiting.len()), (0, 2));
    }
}
