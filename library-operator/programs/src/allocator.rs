//! What the C library keeps of the memory that the program frees.

/// An arena has the memory that a thread frees, for its next use. glibc makes eight for each
/// core, and the walk has eight threads that each read whole folders.
const ARENAS: libc::c_int = 2;

/// The smallest block that goes back to the kernel as soon as it is free, in bytes. Without it,
/// glibc raises the limit after each larger block.
const LARGE_BLOCK: libc::c_int = 128 * 1024;

/// Bounds what stays in the process. It comes before the first thread.
#[allow(unsafe_code)]
pub fn bound_the_arenas() {
    // SAFETY: mallopt takes two integers and no pointer. When it refuses one, the default stays.
    unsafe {
        libc::mallopt(libc::M_ARENA_MAX, ARENAS);
        libc::mallopt(libc::M_MMAP_THRESHOLD, LARGE_BLOCK);
        libc::mallopt(libc::M_TRIM_THRESHOLD, LARGE_BLOCK);
    }
}
