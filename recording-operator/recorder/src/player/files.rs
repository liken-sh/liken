//! Reads the tracks of sessions, from the outbox and from the archive. It
//! opens a file for each read. So no file that the archive's `Job` deletes
//! keeps its space, and a share that came back gives a new handle.

use std::fs::File;
use std::io::{self, ErrorKind};
use std::os::unix::fs::FileExt;
use std::path::{Path, PathBuf};

use rustix::fs::{Mode, OFlags};

use crate::samples::{self, SAMPLE_BYTES};
use crate::wav::{HEADER_BYTES, frames_in, header};

/// Where the sessions are.
#[derive(Clone, Debug)]
pub struct Files {
    pub outbox: PathBuf,
    pub archive: PathBuf,
}

/// Which of the two to read. A share that hangs must not keep anyone from
/// reading the outbox.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Store {
    Outbox,
    Archive,
}

/// One track of a session.
#[derive(Clone, Copy, Debug)]
pub struct Source<'a> {
    pub uid: &'a str,
    /// Its directory below the archive, when the archive has it.
    pub directory: Option<&'a str>,
    pub track: &'a str,
    pub sample_rate: u32,
}

/// Why a read gave nothing.
#[derive(Debug, PartialEq)]
pub enum Fault {
    /// The store has no such file.
    Absent(String),
    Failed(String),
}

impl Fault {
    pub fn message(self) -> String {
        match self {
            Self::Absent(message) | Self::Failed(message) => message,
        }
    }
}

impl Files {
    /// The path of a file of a session, and the one that a message has.
    pub fn path(
        &self,
        store: Store,
        source: &Source,
        name: &str,
    ) -> Result<(PathBuf, String), Fault> {
        let (root, directory) = match (store, source.directory) {
            (Store::Outbox, _) => (&self.outbox, source.uid),
            (Store::Archive, Some(directory)) => (&self.archive, directory),
            (Store::Archive, None) => {
                return Err(Fault::Absent(format!(
                    "The outbox has no file {}/{name}, and the player can't read the archive of this session",
                    source.uid
                )));
            }
        };
        let path = Path::new(directory).join(name);
        let shown = path.display().to_string();
        Ok((root.join(path), shown))
    }

    /// Opens a track. A source with the rate 0 takes any.
    pub fn open(&self, store: Store, source: &Source) -> Result<Track, Fault> {
        let place = match store {
            Store::Outbox => "outbox",
            Store::Archive => "archive",
        };
        let (path, shown) = self.path(store, source, &format!("{}.wav", source.track))?;
        let failed = |error: io::Error| match error.kind() {
            ErrorKind::NotFound | ErrorKind::NotADirectory => {
                Fault::Absent(format!("The {place} has no file {shown}"))
            }
            _ => Fault::Failed(format!("Reading {shown} in the {place} failed: {error}")),
        };
        // Whatever is behind a link could belong to another session, and
        // opening a pipe would wait.
        let flags = OFlags::RDONLY | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
        let file = rustix::fs::open(&path, flags, Mode::empty())
            .map(File::from)
            .map_err(|error| failed(error.into()))?;
        let length = file.metadata().map_err(failed)?.len();
        let mut found = [0; HEADER_BYTES as usize];
        file.read_exact_at(&mut found, 0).map_err(failed)?;
        let [.., a, b, c, d] = found[..RATE_END] else {
            return Err(Fault::Failed(format!("{shown} has no sample rate")));
        };
        let sample_rate = u32::from_le_bytes([a, b, c, d]);
        let is_right = source.sample_rate == 0 || source.sample_rate == sample_rate;
        if !is_right || sample_rate == 0 || !is_header(&found, sample_rate) {
            return Err(Fault::Failed(format!(
                "{shown} in the {place} isn't a track with 24 bits and {} Hz",
                source.sample_rate
            )));
        }
        Ok(Track {
            file,
            shown,
            sample_rate,
            frames: frames_in(length),
        })
    }

    /// Returns how many frames a track has.
    pub fn frames(&self, store: Store, source: &Source) -> Result<u64, Fault> {
        Ok(self.open(store, source)?.frames)
    }

    /// Reads the frames from `first` on, and returns how many the file has of
    /// them. The rest of `samples` doesn't change.
    pub fn read(
        &self,
        store: Store,
        source: &Source,
        first: u64,
        samples: &mut [f32],
    ) -> Result<usize, Fault> {
        self.open(store, source)?.read(first, samples)
    }
}

/// Where the sample rate in a header ends.
const RATE_END: usize = 64;

/// An open file of a track.
pub struct Track {
    file: File,
    shown: String,
    pub sample_rate: u32,
    pub frames: u64,
}

impl Track {
    pub fn read(&self, first: u64, samples: &mut [f32]) -> Result<usize, Fault> {
        let count = (self.frames.saturating_sub(first)).min(samples.len() as u64) as usize;
        let mut bytes = vec![0; count * SAMPLE_BYTES as usize];
        self.file
            .read_exact_at(&mut bytes, HEADER_BYTES + first * SAMPLE_BYTES)
            .map_err(|error| Fault::Failed(format!("Reading {} failed: {error}", self.shown)))?;
        for (sample, bytes) in samples.iter_mut().zip(bytes.as_chunks::<3>().0) {
            *sample = samples::decode(*bytes);
        }
        Ok(count)
    }
}

/// Whether a header is one that the recorder writes, for a mono file with 24
/// bits at this rate. The sizes in it change while the recorder writes, and so
/// does the start when the file gets long.
fn is_header(found: &[u8; HEADER_BYTES as usize], sample_rate: u32) -> bool {
    let want = header(sample_rate, 0);
    // The form, and everything from the format to the id of the data.
    const FORMAT: std::ops::Range<usize> = 48..76;
    matches!(&found[..4], b"RIFF" | b"RF64")
        && found[8..12] == want[8..12]
        && found[FORMAT] == want[FORMAT]
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;
    use std::fs;
    use tempfile::TempDir;

    pub const UID: &str = "5b0e6a1c-77d2-4b57-9a0e-3f4d5c6b7a80";

    /// An outbox and an archive in a directory of their own.
    pub struct Disk {
        pub files: Files,
        _root: TempDir,
    }

    pub fn disk() -> Disk {
        let root = tempfile::tempdir().unwrap();
        let files = Files {
            outbox: root.path().join("outbox"),
            archive: root.path().join("archive"),
        };
        Disk { files, _root: root }
    }

    impl Disk {
        /// Writes a track as the recorder does.
        pub fn track(&self, store: Store, directory: &str, name: &str, rate: u32, samples: &[f32]) {
            let root = match store {
                Store::Outbox => &self.files.outbox,
                Store::Archive => &self.files.archive,
            };
            let directory = root.join(directory);
            fs::create_dir_all(&directory).unwrap();
            let mut data = Vec::new();
            samples::encode(samples, &mut data);
            let bytes = [&header(rate, samples.len() as u64)[..], &data].concat();
            fs::write(directory.join(format!("{name}.wav")), bytes).unwrap();
        }
    }

    pub fn source(directory: Option<&str>) -> Source<'_> {
        Source {
            uid: UID,
            directory,
            track: "guitar",
            sample_rate: 48_000,
        }
    }

    const SAMPLES: [f32; 5] = [0.0, 0.25, -0.5, 0.75, -1.0];

    #[test]
    fn a_track_is_read_from_the_outbox_and_from_the_archive() {
        let disk = disk();
        disk.track(Store::Outbox, UID, "guitar", 48_000, &SAMPLES);
        disk.track(Store::Archive, "room/monday", "guitar", 48_000, &SAMPLES);
        for (store, source) in [
            (Store::Outbox, source(None)),
            (Store::Archive, source(Some("room/monday"))),
        ] {
            assert_eq!(disk.files.frames(store, &source), Ok(5));
            let mut samples = [9.0; 4];
            assert_eq!(disk.files.read(store, &source, 2, &mut samples), Ok(3));
            assert_eq!(samples, [-0.5, 0.75, -1.0, 9.0]);
            assert_eq!(disk.files.read(store, &source, 99, &mut samples), Ok(0));
        }
    }

    #[test]
    fn a_file_that_is_not_there_is_named() {
        let disk = disk();
        let absent = |store, directory| match disk.files.frames(store, &source(directory)) {
            Err(Fault::Absent(message)) => message,
            other => panic!("{other:?}"),
        };
        assert_eq!(
            absent(Store::Outbox, None),
            format!("The outbox has no file {UID}/guitar.wav")
        );
        assert_eq!(
            absent(Store::Archive, Some("room/monday")),
            "The archive has no file room/monday/guitar.wav"
        );
        assert!(absent(Store::Archive, None).contains("can't read the archive"));
    }

    #[test]
    fn a_file_of_another_kind_is_refused() {
        let disk = disk();
        disk.track(Store::Outbox, UID, "guitar", 44_100, &SAMPLES);
        let refused = disk.files.frames(Store::Outbox, &source(None));
        assert!(matches!(refused, Err(Fault::Failed(m)) if m.contains("48000 Hz")));
        let path = disk.files.outbox.join(UID).join("guitar.wav");
        fs::rename(&path, path.with_extension("old")).unwrap();
        std::os::unix::fs::symlink(path.with_extension("old"), &path).unwrap();
        let refused = disk.files.frames(Store::Outbox, &source(None));
        assert!(matches!(refused, Err(Fault::Failed(_))), "{refused:?}");
    }
}
