//! What PipeWire's callbacks cost: they must not allocate, and must not wait
//! for the kernel to supply a page. The allocator belongs to a whole program,
//! so this test has one of its own.

use std::alloc::{GlobalAlloc, Layout, System};
use std::cell::Cell;

use splitter::ring::{self, Reading};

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

fn faults() -> i64 {
    // SAFETY: zeros are a valid rusage, and the pointer is valid for the call.
    unsafe {
        let mut usage: libc::rusage = std::mem::zeroed();
        libc::getrusage(libc::RUSAGE_THREAD, &mut usage);
        usage.ru_minflt
    }
}

/// Runs the callbacks of some cycles, and checks that they neither allocate
/// nor free, and that their memory was written before.
#[track_caller]
fn assert_waits_for_no_memory(cycles: u64, mut cycle: impl FnMut(u64)) {
    // The first one loads the code.
    cycle(0);
    let before = (CALLS.get(), faults());
    (1..=cycles).for_each(cycle);
    let (calls, pages) = (CALLS.get() - before.0, faults() - before.1);
    assert_eq!(calls, 0, "calls of the allocator");
    // The kernel can take a page of the program itself away at any time, and
    // supply it again.
    assert!(pages < 10, "the kernel supplied {pages} pages");
}

const FRAMES: usize = 16;

#[test]
fn what_arrives_never_allocates_or_waits_for_a_page_also_when_nobody_takes_it() {
    let (mut phone, _reader) = ring::inlet(48_000).unwrap();
    let push = |cycle| phone.push(Reading::default(), &[cycle as f32; FRAMES], &[0.5; FRAMES]);
    assert_waits_for_no_memory(5_000, push);
}

#[test]
fn what_goes_out_never_allocates_or_waits_for_a_page_also_when_it_is_empty() {
    let (mut writer, mut reader) = ring::outlet(14, 48_000);
    for piece in 0..2_000 {
        writer.push(piece * FRAMES as u64, &[0.5; 14 * FRAMES]);
    }
    let mut taken = 0;
    let pull = |cycle| {
        reader.pull_at(cycle * FRAMES as u64, FRAMES, 96_000, |_, part| {
            taken += part.len() / 14;
        });
    };
    assert_waits_for_no_memory(3_000, pull);
    assert_eq!(taken, 2_000 * FRAMES);
}
