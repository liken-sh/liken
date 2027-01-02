//! The version of each position that the sidecar reports, in an order that a restart of
//! the container keeps.
//!
//! The container can restart while mpv goes on. So before the sidecar gives versions of
//! the next minute, it saves the last version of that minute on the volume that it shares
//! with mpv. After a restart, every version is later than the saved one. That way the
//! sidecar writes the file once a minute, and not for every position.

use std::fs::{self, File};
use std::io::{self, ErrorKind, Write};
use std::path::{Path, PathBuf};

use progress_clock::{Clock, Version};

const AHEAD: u64 = 60_000;

pub struct Versions {
    clock: Clock,
    file: PathBuf,
    /// The last version that the file covers.
    through: Version,
}

impl Versions {
    /// Starts after `seen`, the newest version that the operator knows of, and after the
    /// one that an earlier container saved in `directory`.
    pub fn open(directory: &Path, seen: Option<Version>, now: u64) -> Result<Self, String> {
        let file = directory.join("progress-clock");
        let mut clock = Clock::default();
        if let Some(seen) = seen {
            clock.observe(seen);
        }
        match fs::read_to_string(&file) {
            Ok(saved) => clock.observe(
                Version::accept(&saved, now)
                    .ok_or_else(|| format!("{} has no version of a position", file.display()))?,
            ),
            Err(error) if error.kind() == ErrorKind::NotFound => {}
            Err(error) => return Err(format!("reading {}: {error}", file.display())),
        }
        Ok(Self {
            clock,
            file,
            through: Version::default(),
        })
    }

    /// The version of one new observation. It fails when the file cannot be written,
    /// because a restarted sidecar could then give an earlier version.
    pub fn next(&mut self, now: u64) -> io::Result<Version> {
        let version = self.clock.next(now)?;
        if version > self.through {
            let through = Version {
                millis: version.millis.max(now.saturating_add(AHEAD)),
                counter: u32::MAX,
                ..version
            };
            self.save(through)?;
            self.through = through;
        }
        Ok(version)
    }

    // A rename replaces the file in one step, so a restart never reads half a version.
    fn save(&self, version: Version) -> io::Result<()> {
        let new = self.file.with_extension("new");
        File::create(&new)?.write_all(version.to_string().as_bytes())?;
        fs::rename(&new, &self.file)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const NOW: u64 = 1_800_000_000_000;

    fn open(directory: &Path, seen: Option<Version>, now: u64) -> Versions {
        Versions::open(directory, seen, now).unwrap()
    }

    #[test]
    fn a_restart_gives_later_versions_also_when_the_clock_goes_back() {
        let directory = tempfile::tempdir().unwrap();
        let mut first = open(directory.path(), None, NOW);
        let before: Vec<Version> = (0..130)
            .map(|second| first.next(NOW + second * 1000).unwrap())
            .collect();
        assert!(before.is_sorted());

        let back = NOW - 30_000;
        let mut restarted = open(directory.path(), None, NOW + 131_000);
        assert!(restarted.next(back).unwrap() > before[129]);
        assert!(restarted.next(back).unwrap() > before[129]);
    }

    #[test]
    fn the_first_version_is_later_than_the_one_that_the_operator_has_seen() {
        let directory = tempfile::tempdir().unwrap();
        let seen = Version {
            millis: NOW + 60_000,
            counter: 7,
            origin: u128::MAX,
        };
        assert!(open(directory.path(), Some(seen), NOW).next(NOW).unwrap() > seen);
    }

    #[test]
    fn the_file_changes_once_a_minute() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join("progress-clock");
        let mut versions = open(directory.path(), None, NOW);
        let mut saved = Vec::new();
        for second in 0..180 {
            versions.next(NOW + second * 1000).unwrap();
            saved.push(fs::read_to_string(&file).unwrap());
        }
        saved.dedup();
        assert_eq!(saved.len(), 3);
    }

    #[test]
    fn a_version_that_cannot_be_saved_is_not_given() {
        let directory = tempfile::tempdir().unwrap();
        let mut versions = open(&directory.path().join("gone"), None, NOW);
        assert!(versions.next(NOW).is_err());
    }

    #[test]
    fn a_file_with_something_else_is_an_error() {
        let directory = tempfile::tempdir().unwrap();
        fs::write(directory.path().join("progress-clock"), "soon").unwrap();
        assert!(Versions::open(directory.path(), None, NOW).is_err());
    }
}
