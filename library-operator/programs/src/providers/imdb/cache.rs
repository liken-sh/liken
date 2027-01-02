//! The cache of the datasets, which all Jobs of a node share. Each file has a directory:
//!
//! ```text
//! title.ratings/
//!   3f2a9c1d0b7e6a54.tsv.gz   the file as IMDb sent it, named by the hash of its tag
//!   current.json              the tag, and when IMDb changed the file
//! ```
//!
//! A Job asks IMDb whether the copy is still the newest. If not, it reads the new file as it
//! arrives and writes it beside the copy, and the new file takes the place of the copy when it is
//! complete.

use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use rustix::fs::{FlockOperation, flock};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use volume::Time;
use volume::Volume;

use super::{Datasets, Row, changed, refused};
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::Response;
use crate::opaque::hexadecimal;

const RECORD: &str = "current.json";

/// How long a Job waits for another one on this node that downloads the same file. The largest one
/// takes minutes on a slow connection.
const LOCK_TIME: Duration = Duration::from_secs(30 * 60);
const LOCK_PAUSE: Duration = Duration::from_millis(500);

/// What is known of a copy.
#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct Record {
    #[serde(default)]
    etag: String,
    #[serde(default)]
    last_modified: String,
    #[serde(default)]
    size: u64,
    #[serde(default)]
    downloaded: String,
}

/// The name has the hash of the tag, because a tag can have any character.
fn copy_name(tag: &str) -> String {
    format!(
        "{}.tsv.gz",
        hexadecimal(&Sha256::digest(tag.as_bytes())[..8])
    )
}

/// The directory of one file, which nobody else on this node uses at the same time.
pub(super) struct Place {
    directory: PathBuf,
    /// Has the lock until it is closed.
    _lock: File,
}

impl Place {
    /// Takes the lock. The directory of the cache itself is never made here: when it is not there,
    /// its volume is not mounted.
    pub(super) fn locked(directory: &Path, clock: &Clock, ending: &Ending) -> Result<Self, String> {
        let failed = |error: io::Error| format!("{}: {error}", directory.display());
        fs::metadata(directory.parent().unwrap_or(directory)).map_err(failed)?;
        match fs::DirBuilder::new().mode(0o755).create(directory) {
            Err(error) if error.kind() != io::ErrorKind::AlreadyExists => {
                return Err(failed(error));
            }
            _ => (),
        }
        let lock = File::open(directory).map_err(failed)?;
        let until = clock.running() + LOCK_TIME;
        // The kernel has no event for the end of a lock. A wait inside the call would not end with
        // the container, and the other Job can need minutes.
        while let Err(error) = flock(&lock, FlockOperation::NonBlockingLockExclusive) {
            if error != rustix::io::Errno::WOULDBLOCK || clock.running() > until {
                return Err(failed(error.into()));
            }
            clock.wait(ending, LOCK_PAUSE)?;
        }
        Ok(Self {
            directory: directory.to_owned(),
            _lock: lock,
        })
    }

    fn copy(&self, tag: &str) -> PathBuf {
        self.directory.join(copy_name(tag))
    }

    /// The record of the copy that is here, and when IMDb changed it. A record that can't be read and
    /// one whose copy is gone count as none.
    fn record(&self) -> Option<(Record, Option<SystemTime>)> {
        let record: Record =
            serde_json::from_slice(&fs::read(self.directory.join(RECORD)).ok()?).ok()?;
        if record.etag.is_empty() || !self.copy(&record.etag).exists() {
            return None;
        }
        let changed = Time::parse(&record.last_modified)?;
        Time::parse(&record.downloaded)?;
        Some((record, (!changed.is_zero()).then(|| changed.system())))
    }
}

impl Datasets {
    pub(super) fn read_through(
        &self,
        place: &Place,
        file: &str,
        keep: &mut dyn FnMut(Row<'_>),
    ) -> Result<Option<SystemTime>, String> {
        let held = place.record();
        let answer = self.get(file, held.as_ref().map(|(record, _)| record.etag.as_str()))?;
        match (answer.status, held) {
            (304, Some((record, changed))) => {
                self.log.line(&format!(
                    "IMDb answered 304 for {file}, so this run reads the cached copy"
                ));
                let copy =
                    File::open(place.copy(&record.etag)).map_err(|error| error.to_string())?;
                self.rows_of(copy, keep)?;
                Ok(changed)
            }
            (200, held) => self.download(place, file, held.map(|(record, _)| record), answer, keep),
            _ => Err(refused(file, &answer)),
        }
    }

    /// Reads a new file, and writes it beside the copy at the same time. A write that fails, as in a
    /// full volume, ends the writes and not the read.
    fn download(
        &self,
        place: &Place,
        file: &str,
        previous: Option<Record>,
        answer: Response,
        keep: &mut dyn FnMut(Row<'_>),
    ) -> Result<Option<SystemTime>, String> {
        let changed = changed(&answer);
        let tag = answer.header("etag").unwrap_or_default().to_owned();
        let length = match answer.header("content-encoding") {
            // The length is then not that of the file.
            Some(_) => None,
            None => answer
                .header("content-length")
                .and_then(|length| length.parse::<u64>().ok()),
        };
        let target = place.copy(&tag);
        let mut beside = Beside::open(self.volume.clone(), self.volume.temporary(&target));
        let mut size = 0;
        self.rows_of(
            Tee {
                from: answer.body,
                into: &mut beside,
                size: &mut size,
            },
            keep,
        )?;
        if let Some(length) = length.filter(|length| *length != size) {
            return Err(format!("IMDb sent {size} of the {length} bytes of {file}"));
        }
        let record = Record {
            etag: tag,
            last_modified: changed.map_or_else(Time::default, Time::from).to_string(),
            size,
            downloaded: Time::from(self.clock.now()).to_string(),
        };
        if let Err(error) = self.land(place, &target, beside, previous, &record) {
            self.log
                .line(&format!("could not keep {file} in the cache: {error}"));
        }
        Ok(changed)
    }

    // The copy, then its record, and then the copy before it goes. A Job that still reads that one
    // has it open, so it reads it to the end.
    fn land(
        &self,
        place: &Place,
        target: &Path,
        mut beside: Beside,
        previous: Option<Record>,
        record: &Record,
    ) -> Result<(), String> {
        beside.complete().map_err(|error| error.to_string())?;
        self.volume
            .land(&beside.path, target)
            .map_err(|error| error.to_string())?;
        beside.landed = true;
        let text = serde_json::to_vec(record).map_err(|error| error.to_string())?;
        self.volume
            .write(&place.directory.join(RECORD), &text)
            .map_err(|error| error.to_string())?;
        let Some(previous) = previous
            .map(|previous| place.copy(&previous.etag))
            .filter(|path| path != target)
        else {
            return Ok(());
        };
        match self.volume.remove_dataset_copy(&previous) {
            Err(error) if !error.not_found() => Err(error.to_string()),
            _ => Ok(()),
        }
    }
}

/// The file beside the copy while it arrives. It is removed when it does not land.
struct Beside {
    volume: Volume,
    path: PathBuf,
    /// The first error ends the writes.
    file: io::Result<File>,
    made: bool,
    landed: bool,
}

impl Beside {
    fn open(volume: Volume, path: PathBuf) -> Self {
        let file = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .mode(0o644)
            .open(&path);
        Self {
            volume,
            path,
            made: file.is_ok(),
            file,
            landed: false,
        }
    }

    fn write(&mut self, bytes: &[u8]) {
        if let Ok(file) = &mut self.file
            && let Err(error) = file.write_all(bytes)
        {
            self.file = Err(error);
        }
    }

    fn complete(&mut self) -> io::Result<()> {
        std::mem::replace(
            &mut self.file,
            Err(io::Error::other("the file is complete")),
        )?
        .sync_all()
    }
}

impl Drop for Beside {
    fn drop(&mut self) {
        if self.made && !self.landed {
            let _ = self.volume.remove_temporary(&self.path);
        }
    }
}

/// Reads a file, and writes what it read.
struct Tee<'a, R> {
    from: R,
    into: &'a mut Beside,
    size: &'a mut u64,
}

impl<R: Read> Read for Tee<'_, R> {
    fn read(&mut self, into: &mut [u8]) -> io::Result<usize> {
        let length = self.from.read(into)?;
        self.into.write(&into[..length]);
        *self.size += length as u64;
        Ok(length)
    }
}
