//! The file operations that a full or failing outbox can refuse.
//!
//! The recorder writes every file of a session through this interface,
//! so a test can run out of space at any write.

use std::fs::{File, OpenOptions};
use std::io;
use std::ops::Range;
use std::os::fd::AsRawFd;
use std::os::unix::fs::FileExt;
use std::path::Path;

use rustix::fs::{FallocateFlags, SeekFrom, fallocate, seek};
use rustix::io::Errno;

pub trait Volume {
    type File: StoredFile;

    /// Opens a file for reading and writing, and creates it when it
    /// doesn't exist.
    fn open(&self, path: &Path) -> io::Result<Self::File>;

    /// The space that this user can still write below `directory`.
    fn free_bytes(&self, directory: &Path) -> io::Result<u64>;
}

pub trait StoredFile {
    fn read_all(&self) -> io::Result<Vec<u8>> {
        self.read_part(0..self.byte_len()?)
    }

    fn read_part(&self, bytes: Range<u64>) -> io::Result<Vec<u8>>;
    /// Returns the holes at or after `start`: the parts of the file whose
    /// contents the storage doesn't have, and which read as zeros. On ext4,
    /// that's also a part that has its space and was never written there.
    /// Zeros that were written are no hole. Returns none when the filesystem
    /// can't tell.
    fn holes(&self, start: u64) -> Vec<Range<u64>>;
    fn put(&self, bytes: &[u8], offset: u64) -> io::Result<()>;
    fn byte_len(&self) -> io::Result<u64>;
    fn resize(&self, bytes: u64) -> io::Result<()>;
    /// Makes sure that writes to the first `bytes` of the file find space,
    /// without changing its length. Shortening the file gives up the space
    /// after its end.
    fn reserve(&self, bytes: u64) -> io::Result<()>;
    /// Starts to write the file's contents to the storage, and doesn't wait
    /// for them.
    fn begin_sync(&self) -> io::Result<()>;
    /// Returns when the contents are written. Only [`sync`](Self::sync) makes
    /// them, and the file's length, survive a power loss.
    fn wait_for_contents(&self) -> io::Result<()>;
    /// Returns when the storage has the file's contents and length.
    fn sync(&self) -> io::Result<()>;
}

/// Does one step for every file, also after an error, and returns the first
/// error. Linux keeps the error of a write with its file until a call for that
/// file returns it. An error that stays there would fail a later sync, and
/// cost its audio too.
pub fn for_each<F>(files: &[F], step: impl Fn(&F) -> io::Result<()>) -> io::Result<()> {
    files.iter().map(step).fold(Ok(()), io::Result::and)
}

/// Returns when the storage has all of these files.
///
/// A file that grew needs a commit of the filesystem's journal, and each
/// commit waits for the storage. On ext4, a commit has the new length of every
/// file whose writing has begun, so one is enough for all of them. It has that
/// length also when the contents aren't written yet, and after a power loss
/// they would be silence. So all the contents come before the first commit.
/// That leaves the commits of other programs on the same filesystem, and
/// [`power_loss`](crate::power_loss) finds what they can leave.
pub fn sync_all<F: StoredFile>(files: &[F]) -> io::Result<()> {
    let began = for_each(files, F::begin_sync);
    let written = for_each(files, F::wait_for_contents);
    let synced = for_each(files, F::sync);
    began.and(written).and(synced)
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
    fn read_part(&self, bytes: Range<u64>) -> io::Result<Vec<u8>> {
        let mut contents = vec![0; (bytes.end - bytes.start) as usize];
        self.read_exact_at(&mut contents, bytes.start)?;
        Ok(contents)
    }

    /// While the page cache has the zeros of a hole, because somebody read
    /// it, Linux says that it's data, and this doesn't find it. That's rare
    /// after a power loss, because the cache is then empty. Never drop the
    /// cache here, as with `posix_fadvise`. When the kernel failed to write
    /// the audio of a killed recorder, it marks the pages as clean, and the
    /// cache then has the only copy.
    fn holes(&self, start: u64) -> Vec<Range<u64>> {
        let mut holes = Vec::new();
        let Ok(length) = self.byte_len() else {
            return holes;
        };
        let mut from = start;
        // Every file has a hole at its end, which isn't one of these.
        while let Ok(hole) = seek(self, SeekFrom::Hole(from))
            && hole < length
        {
            from = match seek(self, SeekFrom::Data(hole)) {
                Ok(data) => data,
                // Nothing but the hole is left.
                Err(Errno::NXIO) => length,
                Err(_) => break,
            };
            holes.push(hole..from);
        }
        holes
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

    fn begin_sync(&self) -> io::Result<()> {
        sync_range(self, libc::SYNC_FILE_RANGE_WRITE)
    }

    fn wait_for_contents(&self) -> io::Result<()> {
        sync_range(
            self,
            libc::SYNC_FILE_RANGE_WAIT_BEFORE
                | libc::SYNC_FILE_RANGE_WRITE
                | libc::SYNC_FILE_RANGE_WAIT_AFTER,
        )
    }

    fn sync(&self) -> io::Result<()> {
        // fdatasync also writes the length, because a reader needs it to
        // reach the data.
        self.sync_data()
    }
}

/// Does these steps for the whole file. An error of a write counts here,
/// because Linux then doesn't return it from the sync again.
///
/// Where the call isn't supported, this does nothing: the sync that follows
/// does all of its work. The errno can't tell the two apart, because a FUSE
/// filesystem can fail a write with any of them. A call without a step can,
/// because it never returns the error of a write.
fn sync_range(file: &File, steps: libc::c_uint) -> io::Result<()> {
    let call = |steps| {
        // SAFETY: the call takes numbers only, and the descriptor is open. A
        // length of 0 means the whole file.
        match unsafe { libc::sync_file_range(file.as_raw_fd(), 0, 0, steps) } {
            0 => Ok(()),
            _ => Err(io::Error::last_os_error()),
        }
    };
    match call(steps) {
        Err(error) if call(0).is_ok() => Err(error),
        _ => Ok(()),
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
    use std::collections::{BTreeMap, BTreeSet};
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
        /// Whether that error comes already when a sync begins.
        pub fails_at_begin: Rc<Cell<bool>>,
        /// How many of the next files that begin a sync can't write their
        /// contents, as while a device resets.
        pub burst: Rc<Cell<u32>>,
        /// The ending of the name of a file that can't be read.
        pub unreadable: Rc<Cell<Option<&'static str>>>,
        /// The files with an error that no call has returned yet.
        failed: Rc<RefCell<BTreeSet<PathBuf>>>,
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

        /// Takes back what was written since the last sync.
        fn lose_unsynced(&self) -> io::Result<()> {
            let unsynced = self.disk.unsynced.borrow_mut().remove(&self.path);
            for (offset, before) in unsynced.unwrap_or_default().iter().rev() {
                self.file.write_all_at(before, *offset)?;
            }
            Ok(())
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
        fn read_part(&self, bytes: Range<u64>) -> io::Result<Vec<u8>> {
            let unreadable = self.disk.unreadable.get();
            if unreadable.is_some_and(|end| self.path.to_string_lossy().ends_with(end)) {
                return Err(rustix::io::Errno::IO.into());
            }
            self.file.read_part(bytes)
        }

        fn holes(&self, start: u64) -> Vec<Range<u64>> {
            self.file.holes(start)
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

        fn begin_sync(&self) -> io::Result<()> {
            if self.disk.fails_at_begin.get() && self.sync_error().is_some() {
                self.sync()?;
            }
            if let Some(left) = self.disk.burst.get().checked_sub(1) {
                self.disk.burst.set(left);
                self.disk.failed.borrow_mut().insert(self.path.clone());
            }
            Ok(())
        }

        fn wait_for_contents(&self) -> io::Result<()> {
            if self.disk.failed.borrow_mut().remove(&self.path) {
                self.lose_unsynced()?;
                return Err(rustix::io::Errno::IO.into());
            }
            Ok(())
        }

        /// A sync that fails loses what was written since the last one, and
        /// the next sync succeeds without it. Linux does the same once it
        /// needs the memory of the pages that it marked as clean.
        fn sync(&self) -> io::Result<()> {
            self.wait_for_contents()?;
            let Some(errno) = self.sync_error() else {
                self.disk.unsynced.borrow_mut().remove(&self.path);
                return Ok(());
            };
            self.lose_unsynced()?;
            Err(io::Error::from_raw_os_error(errno))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;
    use std::rc::Rc;

    /// A journal like ext4's.
    #[derive(Default)]
    struct Journal {
        commits: Cell<u32>,
        /// The files whose writing has begun, and whose contents aren't there.
        unwritten: Cell<u32>,
        /// The files that a power loss after a commit would leave with their
        /// new length and without their contents.
        silent: Cell<u32>,
    }

    /// A file that grew.
    struct Grown {
        journal: Rc<Journal>,
        /// The commit that the file is in, once its writing has begun.
        within: Cell<Option<u32>>,
    }

    impl StoredFile for Grown {
        fn read_part(&self, _: Range<u64>) -> io::Result<Vec<u8>> {
            Ok(Vec::new())
        }

        fn holes(&self, _: u64) -> Vec<Range<u64>> {
            Vec::new()
        }

        fn put(&self, _: &[u8], _: u64) -> io::Result<()> {
            Ok(())
        }

        fn byte_len(&self) -> io::Result<u64> {
            Ok(0)
        }

        fn resize(&self, _: u64) -> io::Result<()> {
            Ok(())
        }

        fn reserve(&self, _: u64) -> io::Result<()> {
            Ok(())
        }

        fn begin_sync(&self) -> io::Result<()> {
            self.within.set(Some(self.journal.commits.get()));
            self.journal.unwritten.update(|files| files + 1);
            Ok(())
        }

        fn wait_for_contents(&self) -> io::Result<()> {
            self.journal.unwritten.update(|files| files - 1);
            Ok(())
        }

        fn sync(&self) -> io::Result<()> {
            let journal = &self.journal;
            if self.within.take() == Some(journal.commits.get()) {
                journal.commits.update(|commits| commits + 1);
                journal
                    .silent
                    .update(|files| files + journal.unwritten.get());
            }
            Ok(())
        }
    }

    #[test]
    fn one_commit_has_every_file_and_each_of_them_has_its_contents() {
        let journal = Rc::new(Journal::default());
        let grown = || Grown {
            journal: Rc::clone(&journal),
            within: Cell::new(None),
        };
        sync_all(&[grown(), grown(), grown()]).unwrap();
        assert_eq!((journal.commits.get(), journal.silent.get()), (1, 0));
    }

    #[test]
    fn a_file_without_support_for_the_first_steps_only_has_the_sync() {
        // Linux refuses these steps for a device with ESPIPE.
        let device = File::open("/dev/null").unwrap();
        device.begin_sync().unwrap();
        device.wait_for_contents().unwrap();
    }

    #[test]
    fn the_parts_of_a_file_that_were_never_written_are_its_holes() {
        let directory = tempfile::tempdir().unwrap();
        let file = Disk.open(&directory.path().join("kick.wav")).unwrap();
        for block in [0, 2] {
            file.put(&[1; 4096], block * 4096).unwrap();
        }
        file.resize(5 * 4096).unwrap();
        let holes = [4096..2 * 4096, 3 * 4096..5 * 4096];
        assert_eq!(file.holes(0), holes);
        assert_eq!(file.holes(2 * 4096), holes[1..]);
        assert_eq!(file.holes(5 * 4096), []);
    }

    #[test]
    fn a_file_without_holes_or_with_no_way_to_tell_has_none() {
        let directory = tempfile::tempdir().unwrap();
        let file = Disk.open(&directory.path().join("kick.wav")).unwrap();
        file.put(&[0; 5000], 0).unwrap();
        assert_eq!(file.holes(0), []);
        let (_reader, writer) = std::io::pipe().unwrap();
        let pipe = File::from(std::os::fd::OwnedFd::from(writer));
        assert_eq!(pipe.holes(0), []);
    }

    #[test]
    fn a_file_is_opened_again_with_what_it_has() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("kick.wav");
        Disk.open(&path).unwrap().put(b"audio", 2).unwrap();
        let file = Disk.open(&path).unwrap();
        sync_all(&[file]).unwrap();
        let file = Disk.open(&path).unwrap();
        assert_eq!(file.read_all().unwrap(), b"\0\0audio");
    }

    #[test]
    fn the_free_space_of_a_volume_is_not_zero() {
        let directory = tempfile::tempdir().unwrap();
        assert!(Disk.free_bytes(directory.path()).unwrap() > 0);
        sync_directory(directory.path()).unwrap();
    }
}
