//! Counts the allocations of a test. A program that plays allocates nothing, because an
//! allocation can wait for the kernel, and then a note is late.
//!
//! ```text
//! #[global_allocator]
//! static COUNTING: Counting = Counting;
//! ```

use std::alloc::{GlobalAlloc, Layout, System};
use std::cell::Cell;
use std::hint::black_box;

use crate::{Follower, Output, Part, Time};

thread_local!(static COUNT: Cell<usize> = const { Cell::new(0) });

/// The system's allocator, which counts for each thread.
pub struct Counting;

// SAFETY: it passes each call to the system's allocator as it is.
#[allow(unsafe_code)]
unsafe impl GlobalAlloc for Counting {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        // At the end of a thread, its count is gone.
        let _ = COUNT.try_with(|count| count.set(count.get() + 1));
        unsafe { System.alloc(layout) }
    }

    unsafe fn dealloc(&self, at: *mut u8, layout: Layout) {
        unsafe { System.dealloc(at, layout) }
    }
}

/// How often this thread allocates while the function runs.
pub fn allocations(run: impl FnOnce()) -> usize {
    let before = COUNT.get();
    drop(black_box(Box::new(before))); // Without the allocator, the count would always be 0.
    assert_eq!(
        COUNT.get(),
        before + 1,
        "the test has no counting allocator"
    );
    run();
    COUNT.get() - before - 1
}

/// Hears nothing and says nothing, so that only the part is counted.
struct Nobody;

impl Output for Nobody {
    fn write(&mut self, _: &[u8]) -> Result<(), String> {
        Ok(())
    }

    fn farewell(&mut self) {}
}

/// How often a part allocates in the bars 2 to 60 of a song in 4/4. The test can send
/// something before each bar, also before the first one.
pub fn in_a_song<P: Part>(
    part: P,
    channel: u8,
    mut before: impl FnMut(&mut Follower<P>, u8),
) -> usize {
    const TICK: Time = 20_833_333;
    let mut to = Follower::new(part, Box::new(Nobody), channel);
    let mut play = |bar: u8| {
        before(&mut to, bar);
        let marker = [0xF0, 0x7F, 0x7F, 3, 1, bar, 0, 0xF7];
        marker
            .iter()
            .for_each(|&byte| to.receive(to.song.now, byte));
        (0..96).for_each(|_| to.receive(to.song.now + TICK, 0xF8));
    };
    play(1);
    allocations(|| (2..=60).for_each(play))
}
