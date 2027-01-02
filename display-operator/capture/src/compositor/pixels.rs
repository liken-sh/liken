//! The memory that the compositor writes a frame into.

use crate::failure::words;
use rustix::fs::{MemfdFlags, ftruncate, memfd_create};
use rustix::mm::{MapFlags, ProtFlags, mmap, munmap};
use std::ffi::c_void;
use std::ops::Deref;
use std::os::fd::{AsFd, BorrowedFd, OwnedFd};
use std::ptr::{NonNull, null_mut};
use std::slice;

/// A file in memory, which the compositor gets too, and its map in this process.
pub struct Pixels {
    file: OwnedFd,
    start: NonNull<c_void>,
    size: usize,
}

impl Pixels {
    /// Makes the memory of a frame.
    pub fn new(size: usize) -> Result<Self, String> {
        let file = memfd_create("liken-capture", MemfdFlags::CLOEXEC).map_err(|error| {
            format!(
                "creating a memfd for the capture buffer: {}",
                words(error.into())
            )
        })?;
        ftruncate(&file, size as u64).map_err(|error| {
            format!(
                "sizing the capture buffer to {size} bytes: {}",
                words(error.into())
            )
        })?;
        // SAFETY: the kernel chooses a free address, and the map goes away only in `drop`.
        #[allow(unsafe_code)]
        let start = unsafe {
            mmap(
                null_mut(),
                size,
                ProtFlags::READ,
                MapFlags::SHARED,
                &file,
                0,
            )
        };
        let start = start
            .ok()
            .and_then(NonNull::new)
            .ok_or_else(|| format!("mapping the capture buffer of {size} bytes failed"))?;
        Ok(Pixels { file, start, size })
    }

    /// The file, for the compositor.
    pub fn file(&self) -> BorrowedFd<'_> {
        self.file.as_fd()
    }
}

/// The bytes are those of the last frame. The compositor writes them only between a request for a
/// capture and its answer, and the session holds no slice during that time.
impl Deref for Pixels {
    type Target = [u8];

    fn deref(&self) -> &[u8] {
        // SAFETY: the map has `size` bytes, which stay until `drop`, and nobody writes them while
        // the slice is there, as the comment above says.
        #[allow(unsafe_code)]
        unsafe {
            slice::from_raw_parts(self.start.as_ptr().cast(), self.size)
        }
    }
}

impl Drop for Pixels {
    fn drop(&mut self) {
        // SAFETY: `new` made this map with this size, and no slice of it outlives `self`.
        #[allow(unsafe_code)]
        let _ = unsafe { munmap(self.start.as_ptr(), self.size) };
    }
}
