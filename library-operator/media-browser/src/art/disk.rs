// The disk cache stores the scaled result under the same key as memory.
// Each request still stats its source before a hit, so replacement invalidates
// the local result without reading the source bytes.

use std::fs::{self, File, OpenOptions};
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Mutex, MutexGuard};

use super::key::Key;
use super::store::Scaled;

// The adopt module: the cache of an older release, in the root of the volume.
mod adopt;
mod format;
mod trim;

pub(super) use format::SourceStamp;
use format::{FileRead, ReadOutcome};
use trim::Index;

// The directory of the entries. Its name changes with their form.
const VERSION: &str = "v1";

/// The default disk cache holds 512 MiB of scaled art.
pub const DEFAULT_BUDGET: usize = 512 * 1024 * 1024;

static WARNED: AtomicBool = AtomicBool::new(false);
static TEMP_ID: AtomicU64 = AtomicU64::new(0);

pub(super) enum Result {
    Cache(Scaled),
    Source(Option<Scaled>),
}

struct State {
    version: PathBuf,
    index: Mutex<Index>,
    writes: AtomicBool,
}

pub(super) struct DiskCache {
    state: Option<State>,
}

impl DiskCache {
    pub(super) fn new(root: PathBuf) -> Self {
        Self::with_budget(root, DEFAULT_BUDGET)
    }

    pub(super) fn with_budget(root: PathBuf, budget: usize) -> Self {
        if let Err(reason) = adopt::adopt(&root) {
            eprintln!(
                "media-browser: the directory {VERSION} beside the art cache {} stays where it \
                 is: {reason}. If an older release kept its art there, delete it to free the space",
                root.display()
            );
        }
        match open(root, budget) {
            Ok(state) => Self { state: Some(state) },
            Err(error) => {
                warn_once(&error);
                Self { state: None }
            }
        }
    }

    /// The stored result, or a decode of the source. The stamp says that the
    /// decode can be kept, which the caller does with `keep` once nobody
    /// waits for the art.
    pub(super) fn resolve<F>(
        &self,
        key: &Key,
        source: &Path,
        mut decode: F,
    ) -> (Result, Option<SourceStamp>)
    where
        F: FnMut() -> Option<Scaled>,
    {
        let Some(state) = &self.state else {
            return (Result::Source(decode()), None);
        };
        let first = source_stamp(source);
        match first {
            Ok(Some(stamp)) => {
                if let Some(scaled) = state.load(key, Some(stamp)) {
                    return (Result::Cache(scaled), None);
                }
                let (scaled, stable) = decode_stable(stamp, &mut decode, || source_stamp(source));
                (Result::Source(scaled), stable)
            }
            Err(error) if error.kind() == ErrorKind::NotFound => {
                // A deleted source can use the last result. Every other metadata
                // error refuses stale data because it cannot prove the identity.
                if let Some(scaled) = state.load(key, None) {
                    return (Result::Cache(scaled), None);
                }
                (Result::Source(decode()), None)
            }
            Ok(None) | Err(_) => (Result::Source(decode()), None),
        }
    }

    /// Store a decode under the stamp its source had.
    pub(super) fn keep(&self, key: &Key, stamp: SourceStamp, scaled: &Scaled) {
        if let Some(state) = &self.state {
            state.store(key, stamp, scaled);
        }
    }
}

impl State {
    fn index(&self) -> MutexGuard<'_, Index> {
        self.index
            .lock()
            .expect("the disk cache mutex is never poisoned")
    }

    fn load(&self, key: &Key, source: Option<SourceStamp>) -> Option<Scaled> {
        let path = trim::path(&self.version, key)?;
        let file = {
            let mut index = self.index();
            if !index.contains(&path) {
                return None;
            }
            match format::read_file(&path, key) {
                Ok(FileRead::Bytes(bytes)) => bytes,
                Ok(FileRead::Invalid) => {
                    remove_invalid(&path, &mut index);
                    return None;
                }
                Err(error) if error.kind() == ErrorKind::NotFound => {
                    index.forget(&path);
                    return None;
                }
                Err(_) => return None,
            }
        };
        match format::parse(&file, key, source) {
            ReadOutcome::Hit(scaled) => {
                self.index().read(&path);
                Some(scaled)
            }
            ReadOutcome::MetadataMiss => None,
            ReadOutcome::Invalid => {
                let mut index = self.index();
                remove_invalid(&path, &mut index);
                None
            }
        }
    }

    fn store(&self, key: &Key, stamp: SourceStamp, scaled: &Scaled) {
        if !self.writes.load(Ordering::Acquire) {
            return;
        }
        let Some(bytes) = format::encode(key, stamp, scaled) else {
            return;
        };
        if let Err(error) = self.publish(key, &bytes) {
            self.writes.store(false, Ordering::Release);
            warn_once(&error);
        }
    }

    fn publish(&self, key: &Key, bytes: &[u8]) -> std::io::Result<()> {
        self.publish_with_flush(key, bytes, File::sync_all)
    }

    fn publish_with_flush<F>(&self, key: &Key, bytes: &[u8], flush: F) -> std::io::Result<()>
    where
        F: FnOnce(&File) -> std::io::Result<()>,
    {
        let Some(path) = trim::path(&self.version, key) else {
            self.writes.store(false, Ordering::Release);
            return Err(std::io::Error::other("the art cache key is too long"));
        };
        let Some(parent) = path.parent() else {
            self.writes.store(false, Ordering::Release);
            return Err(std::io::Error::other("the art cache path has no parent"));
        };
        let prepared = (|| {
            fs::create_dir_all(parent)?;
            validate_shard(parent)?;
            let temp_path = parent.join(format!(
                ".tmp-{}-{}",
                std::process::id(),
                TEMP_ID.fetch_add(1, Ordering::Relaxed)
            ));
            let mut temp = TempFile::create(temp_path)?;
            temp.file.write_all(bytes)?;
            flush(&temp.file)?;
            Ok(temp)
        })();
        let mut temp = match prepared {
            Ok(temp) => temp,
            Err(error) => {
                self.writes.store(false, Ordering::Release);
                return Err(error);
            }
        };
        let mut index = self.index();
        if !self.writes.load(Ordering::Acquire) {
            return Ok(());
        }
        let committed = (|| {
            validate_shard(parent)?;
            fs::rename(&temp.path, &path)?;
            temp.published = true;
            let metadata = path.symlink_metadata()?;
            if !metadata.file_type().is_file() {
                return Err(std::io::Error::other("the art cache entry is not a file"));
            }
            index.published(path.clone(), metadata)
        })();
        if committed.is_err() {
            self.writes.store(false, Ordering::Release);
        }
        committed
    }
}

fn open(root: PathBuf, budget: usize) -> std::io::Result<State> {
    let version = root.join(VERSION);
    fs::create_dir_all(&version)?;
    let file_type = version.symlink_metadata()?.file_type();
    if !file_type.is_dir() || file_type.is_symlink() {
        return Err(std::io::Error::other(
            "the art cache version is not a directory",
        ));
    }
    let index = Index::scan(&version, budget)?;
    Ok(State {
        version,
        index: Mutex::new(index),
        writes: AtomicBool::new(true),
    })
}

fn validate_shard(path: &Path) -> std::io::Result<()> {
    let file_type = path.symlink_metadata()?.file_type();
    if !file_type.is_dir() || file_type.is_symlink() {
        return Err(std::io::Error::other(
            "the art cache shard is not a directory",
        ));
    }
    Ok(())
}

fn source_stamp(path: &Path) -> std::io::Result<Option<SourceStamp>> {
    Ok(SourceStamp::from_metadata(&path.metadata()?))
}

fn decode_stable<F, S>(
    before: SourceStamp,
    decode: &mut F,
    mut stamp: S,
) -> (Option<Scaled>, Option<SourceStamp>)
where
    F: FnMut() -> Option<Scaled>,
    S: FnMut() -> std::io::Result<Option<SourceStamp>>,
{
    let first = decode();
    let Ok(Some(after)) = stamp() else {
        return (first, None);
    };
    if after == before {
        let stable = first.as_ref().map(|_| after);
        return (first, stable);
    }
    let second = decode();
    let stable = match stamp() {
        Ok(Some(final_stamp)) if final_stamp == after && second.is_some() => Some(final_stamp),
        _ => None,
    };
    (second, stable)
}

fn remove_invalid(path: &Path, index: &mut Index) {
    let _ = fs::remove_file(path);
    index.forget(path);
}

fn warn_once(error: &std::io::Error) {
    if !WARNED.swap(true, Ordering::Relaxed) {
        eprintln!("media-browser: the art disk cache failed: {error}");
    }
}

struct TempFile {
    path: PathBuf,
    file: File,
    published: bool,
}

impl TempFile {
    fn create(path: PathBuf) -> std::io::Result<Self> {
        let file = OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&path)?;
        Ok(Self {
            path,
            file,
            published: false,
        })
    }
}

impl Drop for TempFile {
    fn drop(&mut self) {
        if !self.published {
            let _ = fs::remove_file(&self.path);
        }
    }
}

#[cfg(test)]
mod tests;
