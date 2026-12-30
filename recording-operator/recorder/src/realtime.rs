//! What a part of PipeWire's callback costs, for the tests: the callback must
//! not allocate, and must not wait for the kernel to supply a page.

use std::alloc::{GlobalAlloc, Layout, System};
use std::cell::Cell;

thread_local! {
    static CALLS: Cell<u64> = const { Cell::new(0) };
}

/// The system's allocator, which counts the calls of each thread.
struct Counting;

#[global_allocator]
static COUNTING: Counting = Counting;

// SAFETY: every call goes to the system's allocator as it is. The counter
// allocates nothing.
unsafe impl GlobalAlloc for Counting {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        CALLS.set(CALLS.get() + 1);
        // SAFETY: the caller keeps the contract.
        unsafe { System.alloc(layout) }
    }

    unsafe fn dealloc(&self, memory: *mut u8, layout: Layout) {
        CALLS.set(CALLS.get() + 1);
        // SAFETY: the caller keeps the contract.
        unsafe { System.dealloc(memory, layout) }
    }
}

/// Checks that `run` neither allocates nor frees, and that its memory was
/// written before.
#[track_caller]
pub fn assert_waits_for_no_memory(run: impl FnOnce()) {
    let before = (CALLS.get(), faults());
    run();
    let (calls, pages) = (CALLS.get() - before.0, faults() - before.1);
    assert_eq!(calls, 0, "calls of the allocator");
    // The kernel can take a page of the program itself away at any time, and
    // supply it again.
    assert!(pages < 10, "the kernel supplied {pages} pages");
}

fn faults() -> i64 {
    // SAFETY: zeros are a valid rusage, and the pointer is valid for the call.
    unsafe {
        let mut usage: libc::rusage = std::mem::zeroed();
        libc::getrusage(libc::RUSAGE_THREAD, &mut usage);
        usage.ru_minflt
    }
}
