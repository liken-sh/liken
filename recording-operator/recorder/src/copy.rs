//! Copies one file into the archive in a way that a crash can't turn
//! into a lost or a damaged file.

use std::alloc::{Layout, alloc_zeroed, dealloc, handle_alloc_error};
use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Write};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::ptr::NonNull;

use rustix::fs::{Advice, CWD, OFlags, RenameFlags, fadvise, renameat_with};
use rustix::io::Errno;
use sha2::{Digest, Sha256};

/// How much is read and written at one time.
const CHUNK_BYTES: usize = 1024 * 1024;

/// How much of a copy can wait in memory for the storage.
///
/// Written pages count against the container's memory limit until the
/// storage has them. The kernel doesn't slow down a program that writes
/// to NFS faster than the server takes the data. It kills the program at
/// the limit. So the copy itself waits for the storage, and this must
/// stay far below the limit in the operator's sessionjob.go.
const UNSYNCED_BYTES: usize = 16 * CHUNK_BYTES;

/// Direct reads need a buffer, an offset, and a length that are
/// multiples of the storage's block size. No common device has a larger
/// block than this.
const ALIGNMENT: usize = 4096;

pub type Sha = [u8; 32];

/// Copies a file, and returns when the storage has the copy. The hash is
/// of the bytes that were read.
///
/// A stretch of zeros becomes a hole in the copy, because the silence of
/// a long gap would otherwise take hours to send over a network.
pub fn copy(from: &Path, to: &Path) -> io::Result<Sha> {
    copy_in_parts(from, to, File::sync_data)
}

/// `sync` returns when the storage has what was written to the file.
fn copy_in_parts(
    from: &Path,
    to: &Path,
    mut sync: impl FnMut(&File) -> io::Result<()>,
) -> io::Result<Sha> {
    // An earlier run can have left part of a copy.
    remove_if_exists(to)?;
    let mut source = File::open(from)?;
    let mut target = OpenOptions::new().write(true).create_new(true).open(to)?;
    let mut hash = Sha256::new();
    let mut chunk = vec![0; CHUNK_BYTES];
    let mut length = 0;
    let mut unsynced = 0;
    loop {
        let bytes = source.read(&mut chunk)?;
        if bytes == 0 {
            break;
        }
        let read = &chunk[..bytes];
        hash.update(read);
        if read.iter().any(|byte| *byte != 0) {
            io::Seek::seek(&mut target, io::SeekFrom::Start(length))?;
            target.write_all(read)?;
            unsynced += bytes;
        }
        if unsynced >= UNSYNCED_BYTES {
            sync(&target)?;
            unsynced = 0;
        }
        length += bytes as u64;
    }
    target.set_len(length)?;
    target.sync_all()?;
    Ok(hash.finalize().into())
}

/// A file that is written from its start to its end, and hashed on the way.
pub struct Output {
    /// `None` for an output that only counts and hashes.
    file: Option<File>,
    hash: Sha256,
    length: u64,
    unsynced: usize,
}

impl Output {
    pub fn create(path: &Path) -> io::Result<Self> {
        // An earlier run can have left part of a file.
        remove_if_exists(path)?;
        let file = OpenOptions::new().write(true).create_new(true).open(path)?;
        Ok(Self {
            file: Some(file),
            ..Self::nowhere()
        })
    }

    /// Saves nothing.
    pub fn nowhere() -> Self {
        Self {
            file: None,
            hash: Sha256::new(),
            length: 0,
            unsynced: 0,
        }
    }

    /// Returns the hash and the length when the storage has the file.
    pub fn finish(self) -> io::Result<(Sha, u64)> {
        if let Some(file) = &self.file {
            file.sync_all()?;
        }
        Ok((self.hash.finalize().into(), self.length))
    }
}

impl Write for Output {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        let written = match &mut self.file {
            Some(file) => file.write(bytes)?,
            None => bytes.len(),
        };
        self.hash.update(&bytes[..written]);
        self.length += written as u64;
        self.unsynced += written;
        if self.unsynced >= UNSYNCED_BYTES {
            if let Some(file) = &self.file {
                file.sync_data()?;
            }
            self.unsynced = 0;
        }
        Ok(written)
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

pub fn remove_if_exists(path: &Path) -> io::Result<()> {
    match fs::remove_file(path) {
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(()),
        result => result,
    }
}

/// Hashes a file as the storage has it, and not as this machine's page
/// cache does.
///
/// An NFS client keeps the pages that it wrote, so an ordinary read
/// after a write never leaves this machine. `O_DIRECT` reads from the
/// server. A filesystem that refuses it gets its cached pages dropped,
/// which the kernel may do in part.
pub fn hash_from_storage(path: &Path) -> io::Result<Sha> {
    let direct = OpenOptions::new()
        .read(true)
        .custom_flags(OFlags::DIRECT.bits() as i32)
        .open(path)
        .and_then(hash);
    match direct {
        Err(error) if error.raw_os_error() == Some(Errno::INVAL.raw_os_error()) => {
            hash_without_cache(path)
        }
        result => result,
    }
}

fn hash_without_cache(path: &Path) -> io::Result<Sha> {
    let file = File::open(path)?;
    // The kernel drops only pages that the storage already has.
    file.sync_all()?;
    fadvise(&file, 0, None, Advice::DontNeed)?;
    hash(file)
}

pub fn hash_bytes(bytes: &[u8]) -> Sha {
    Sha256::digest(bytes).into()
}

/// The form in which `sha256sum` prints a hash.
pub fn to_hex(sha: &Sha) -> String {
    sha.iter().map(|byte| format!("{byte:02x}")).collect()
}

/// Hashes a file on this machine.
pub fn hash_file(path: &Path) -> io::Result<Sha> {
    hash(File::open(path)?)
}

fn hash(mut file: File) -> io::Result<Sha> {
    let mut hash = Sha256::new();
    let mut chunk = AlignedBuffer::new();
    let mut left = file.metadata()?.len();
    // A direct read past the end of the file can fail, because the end
    // isn't a multiple of the block size. So the length ends the loop.
    while left > 0 {
        let bytes = file.read(chunk.as_mut())?;
        if bytes == 0 {
            return Err(io::ErrorKind::UnexpectedEof.into());
        }
        hash.update(&chunk.as_mut()[..bytes]);
        left = left.saturating_sub(bytes as u64);
    }
    Ok(hash.finalize().into())
}

/// A chunk of memory at an address that direct reads accept.
struct AlignedBuffer(NonNull<u8>);

impl AlignedBuffer {
    const LAYOUT: Layout = match Layout::from_size_align(CHUNK_BYTES, ALIGNMENT) {
        Ok(layout) => layout,
        Err(_) => panic!("the alignment is not a power of two"),
    };

    fn new() -> Self {
        // SAFETY: the layout's size isn't zero.
        let memory = unsafe { alloc_zeroed(Self::LAYOUT) };
        Self(NonNull::new(memory).unwrap_or_else(|| handle_alloc_error(Self::LAYOUT)))
    }

    fn as_mut(&mut self) -> &mut [u8] {
        // SAFETY: the allocation has CHUNK_BYTES initialized bytes, and
        // the borrow of self keeps every other reference away.
        unsafe { std::slice::from_raw_parts_mut(self.0.as_ptr(), CHUNK_BYTES) }
    }
}

impl Drop for AlignedBuffer {
    fn drop(&mut self) {
        // SAFETY: `new` allocated the memory with the same layout.
        unsafe { dealloc(self.0.as_ptr(), Self::LAYOUT) }
    }
}

/// How to give a file its final name.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Naming {
    /// One rename that fails when the name is taken.
    Rename,
    /// A second name for the file, and then the removal of the first.
    /// Creating a link also fails when the name is taken.
    Link,
}

/// Renames a file, and fails with `AlreadyExists` instead of replacing
/// one.
///
/// Many archives are NFS or SMB shares, which refuse a rename that
/// doesn't replace. Those get a link instead. `linked` runs between the
/// link and the removal of the old name. A crash there leaves the file
/// with both names.
pub fn rename_without_replacing(
    from: &Path,
    to: &Path,
    naming: Naming,
    linked: impl FnOnce(),
) -> io::Result<()> {
    if naming == Naming::Rename {
        match renameat_with(CWD, from, CWD, to, RenameFlags::NOREPLACE) {
            Err(Errno::INVAL | Errno::NOSYS | Errno::OPNOTSUPP) => {}
            result => return Ok(result?),
        }
    }
    fs::hard_link(from, to)?;
    linked();
    fs::remove_file(from)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::fs::MetadataExt;

    /// Longer than a chunk, with an end that isn't aligned.
    fn contents() -> Vec<u8> {
        (0..CHUNK_BYTES + 12_345).map(|i| (i % 251) as u8).collect()
    }

    #[test]
    fn a_copy_has_the_same_bytes_and_the_same_hash_from_the_cache_and_the_storage() {
        let directory = tempfile::tempdir().unwrap();
        let (from, to) = (directory.path().join("a"), directory.path().join("b"));
        fs::write(&from, contents()).unwrap();
        fs::write(&to, "part of an earlier copy").unwrap();
        let hash = copy(&from, &to).unwrap();
        assert_eq!(fs::read(&to).unwrap(), contents());
        assert_eq!(hash, hash_bytes(&contents()));
        assert_eq!(
            [
                hash_from_storage(&to).unwrap(),
                hash_without_cache(&to).unwrap(),
                hash_file(&to).unwrap()
            ],
            [hash; 3]
        );
    }

    #[test]
    fn a_long_copy_waits_for_the_storage_before_it_fills_the_memory() {
        let directory = tempfile::tempdir().unwrap();
        let (from, to) = (directory.path().join("a"), directory.path().join("b"));
        fs::write(&from, vec![1; 2 * UNSYNCED_BYTES + 12_345]).unwrap();
        let mut synced = Vec::new();
        copy_in_parts(&from, &to, |file| {
            synced.push(file.metadata()?.len());
            Ok(())
        })
        .unwrap();
        let part = UNSYNCED_BYTES as u64;
        assert_eq!(synced, [part, 2 * part]);
    }

    #[test]
    fn silence_is_copied_as_a_hole() {
        let directory = tempfile::tempdir().unwrap();
        let (from, to) = (directory.path().join("a"), directory.path().join("b"));
        fs::write(&from, contents()).unwrap();
        let silence = 20 * CHUNK_BYTES as u64;
        OpenOptions::new()
            .write(true)
            .open(&from)
            .unwrap()
            .set_len(silence)
            .unwrap();
        let hash = copy(&from, &to).unwrap();
        assert_eq!(hash, hash_file(&from).unwrap());
        assert_eq!(hash, hash_from_storage(&to).unwrap());
        let copy = fs::metadata(&to).unwrap();
        assert_eq!(copy.len(), silence);
        assert!(
            copy.blocks() * 512 < 4 * CHUNK_BYTES as u64,
            "{} blocks",
            copy.blocks()
        );
    }

    #[test]
    fn a_taken_name_is_never_replaced() {
        for naming in [Naming::Rename, Naming::Link] {
            let directory = tempfile::tempdir().unwrap();
            let [from, to, free] = ["from", "to", "free"].map(|name| directory.path().join(name));
            fs::write(&from, "new").unwrap();
            fs::write(&to, "old").unwrap();
            let error = rename_without_replacing(&from, &to, naming, || ()).unwrap_err();
            assert_eq!(error.kind(), io::ErrorKind::AlreadyExists, "by {naming:?}");
            assert_eq!(fs::read_to_string(&to).unwrap(), "old");
            rename_without_replacing(&from, &free, naming, || ()).unwrap();
            assert_eq!(
                (fs::read_to_string(&free).unwrap(), from.exists()),
                ("new".into(), false)
            );
        }
    }
}
