//! The file operations that a full or failing outbox can refuse.
//!
//! The recorder writes every file of a session through this interface,
//! so a test can run out of space at any write.

use std::fs::{File, OpenOptions};
use std::io;
use std::os::unix::fs::FileExt;
use std::path::Path;

use rustix::fs::{FallocateFlags, fallocate};

pub trait Volume {
    type File: StoredFile;

    /// Opens a file for reading and writing, and creates it when it
    /// doesn't exist.
    fn open(&self, path: &Path) -> io::Result<Self::File>;

    /// The space that this user can still write below `directory`.
    fn free_bytes(&self, directory: &Path) -> io::Result<u64>;
}

pub trait StoredFile {
    fn read_all(&self) -> io::Result<Vec<u8>>;
    fn put(&self, bytes: &[u8], offset: u64) -> io::Result<()>;
    fn byte_len(&self) -> io::Result<u64>;
    fn resize(&self, bytes: u64) -> io::Result<()>;
    /// Makes sure that writes to the first `bytes` of the file find space,
    /// without changing its length. Shortening the file gives up the space
    /// after its end.
    fn reserve(&self, bytes: u64) -> io::Result<()>;
    /// Returns when the storage has the file's contents and length.
    fn sync(&self) -> io::Result<()>;
}

/// The filesystem.
#[derive(Clone, Copy, Debug)]
pub struct Disk;

impl Volume for Disk {
    type File = File;

    fn open(&self, path: &Path) -> io::Result<File> {
        OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .open(path)
    }

    fn free_bytes(&self, directory: &Path) -> io::Result<u64> {
        let space = rustix::fs::statvfs(directory)?;
        // f_bavail leaves out the blocks that only root can use.
        Ok(space.f_bavail * space.f_frsize)
    }
}

impl StoredFile for File {
    fn read_all(&self) -> io::Result<Vec<u8>> {
        let mut bytes = vec![0; self.byte_len()? as usize];
        self.read_exact_at(&mut bytes, 0)?;
        Ok(bytes)
    }

    fn put(&self, bytes: &[u8], offset: u64) -> io::Result<()> {
        self.write_all_at(bytes, offset)
    }

    fn byte_len(&self) -> io::Result<u64> {
        Ok(self.metadata()?.len())
    }

    fn resize(&self, bytes: u64) -> io::Result<()> {
        self.set_len(bytes)
    }

    fn reserve(&self, bytes: u64) -> io::Result<()> {
        Ok(fallocate(self, FallocateFlags::KEEP_SIZE, 0, bytes)?)
    }

    fn sync(&self) -> io::Result<()> {
        // fdatasync also writes the length, because a reader needs it to
        // reach the data.
        self.sync_data()
    }
}

/// Makes the names in a directory survive a power loss. A new, renamed,
/// or deleted file isn't durable until its directory is.
pub fn sync_directory(directory: &Path) -> io::Result<()> {
    File::open(directory)?.sync_all()
}

#[cfg(test)]
pub mod limited {
    //! A volume on the real filesystem that runs out of space, or fails,
    //! when a test says so.

    use super::*;
    use std::cell::{Cell, RefCell};
    use std::collections::BTreeMap;
    use std::path::PathBuf;
    use std::rc::Rc;

    /// What a file had at an offset before a write.
    type Before = (u64, Vec<u8>);

    #[derive(Clone, Default)]
    pub struct LimitedDisk {
        /// The bytes that can still be written past the end of what each
        /// file has written or reserved before.
        pub free: Rc<Cell<u64>>,
        /// The error of every sync, as an errno.
        pub sync_error: Rc<Cell<Option<i32>>>,
        /// The endings of the names of the files whose syncs have that
        /// error, or `None` for every file.
        pub sync_error_in: Rc<Cell<Option<&'static [&'static str]>>>,
        written: Rc<RefCell<BTreeMap<PathBuf, u64>>>,
        /// The writes to each file since its last sync.
        unsynced: Rc<RefCell<BTreeMap<PathBuf, Vec<Before>>>>,
    }

    pub struct LimitedFile {
        file: File,
        path: PathBuf,
        disk: LimitedDisk,
    }

    impl LimitedDisk {
        pub fn with_free(bytes: u64) -> Self {
            let disk = Self::default();
            disk.free.set(bytes);
            disk
        }
    }

    impl LimitedFile {
        fn write(&self, bytes: &[u8], offset: u64) -> io::Result<()> {
            let length = self.file.byte_len()?;
            let kept = length.saturating_sub(offset).min(bytes.len() as u64);
            let mut before = vec![0; bytes.len()];
            self.file
                .read_exact_at(&mut before[..kept as usize], offset)?;
            let mut unsynced = self.disk.unsynced.borrow_mut();
            let unsynced = unsynced.entry(self.path.clone()).or_default();
            unsynced.push((offset, before));
            self.file.write_all_at(bytes, offset)
        }

        fn sync_error(&self) -> Option<i32> {
            let name = self.path.to_string_lossy();
            let fails = |names: &[&str]| names.iter().any(|end| name.ends_with(end));
            self.disk
                .sync_error
                .get()
                .filter(|_| self.disk.sync_error_in.get().is_none_or(fails))
        }
    }

    impl Volume for LimitedDisk {
        type File = LimitedFile;

        fn open(&self, path: &Path) -> io::Result<LimitedFile> {
            Ok(LimitedFile {
                file: Disk.open(path)?,
                path: path.to_owned(),
                disk: self.clone(),
            })
        }

        fn free_bytes(&self, _: &Path) -> io::Result<u64> {
            Ok(self.free.get())
        }
    }

    impl StoredFile for LimitedFile {
        fn read_all(&self) -> io::Result<Vec<u8>> {
            self.file.read_all()
        }

        fn put(&self, bytes: &[u8], offset: u64) -> io::Result<()> {
            let mut written = self.disk.written.borrow_mut();
            let written = written.entry(self.path.clone()).or_default();
            let end = offset + bytes.len() as u64;
            let new = end.saturating_sub(offset.max(*written));
            let free = self.disk.free.get();
            if new > free {
                // Like a real filesystem, it writes what still fits.
                self.disk.free.set(0);
                let fits = bytes.len() - (new - free) as usize;
                self.write(&bytes[..fits], offset)?;
                return Err(rustix::io::Errno::NOSPC.into());
            }
            self.disk.free.set(free - new);
            *written = end.max(*written);
            self.write(bytes, offset)
        }

        fn byte_len(&self) -> io::Result<u64> {
            self.file.byte_len()
        }

        fn resize(&self, bytes: u64) -> io::Result<()> {
            let mut unsynced = self.disk.unsynced.borrow_mut();
            for (offset, before) in unsynced.entry(self.path.clone()).or_default() {
                before.truncate(bytes.saturating_sub(*offset) as usize);
            }
            self.file.resize(bytes)
        }

        fn reserve(&self, bytes: u64) -> io::Result<()> {
            let mut written = self.disk.written.borrow_mut();
            let written = written.entry(self.path.clone()).or_default();
            let new = bytes.saturating_sub(*written);
            if new > self.disk.free.get() {
                return Err(rustix::io::Errno::NOSPC.into());
            }
            self.disk.free.set(self.disk.free.get() - new);
            *written = bytes.max(*written);
            Ok(())
        }

        /// A sync that fails loses what was written since the last one, and
        /// the next sync succeeds without it. Linux does the same once it
        /// needs the memory of the pages that it marked as clean.
        fn sync(&self) -> io::Result<()> {
            let unsynced = self.disk.unsynced.borrow_mut().remove(&self.path);
            let Some(errno) = self.sync_error() else {
                return Ok(());
            };
            for (offset, before) in unsynced.unwrap_or_default().iter().rev() {
                self.file.write_all_at(before, *offset)?;
            }
            Err(io::Error::from_raw_os_error(errno))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_file_is_opened_again_with_what_it_has() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("kick.wav");
        Disk.open(&path).unwrap().put(b"audio", 2).unwrap();
        let file = Disk.open(&path).unwrap();
        file.sync().unwrap();
        assert_eq!(file.read_all().unwrap(), b"\0\0audio");
    }

    #[test]
    fn the_free_space_of_a_volume_is_not_zero() {
        let directory = tempfile::tempdir().unwrap();
        assert!(Disk.free_bytes(directory.path()).unwrap() > 0);
        sync_directory(directory.path()).unwrap();
    }
}
