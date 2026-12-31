//! The ear runs in a thread that takes sound as it comes, so it allocates nothing after its start.
#![allow(
    unsafe_code,
    reason = "a global allocator that counts can't be made without it"
)]

use std::alloc::{GlobalAlloc, Layout, System};
use std::cell::Cell;
use std::sync::Arc;

use chord_ear::net::{Model, Net};
use chord_ear::{Beat, Ear, SECOND, State};

struct Counting;

thread_local! {
    static ALLOCATIONS: Cell<usize> = const { Cell::new(0) };
}

// SAFETY: Each method passes its arguments on to the system's allocator as they are.
unsafe impl GlobalAlloc for Counting {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        ALLOCATIONS.with(|count| count.set(count.get() + 1));
        unsafe { System.alloc(layout) }
    }

    unsafe fn dealloc(&self, at: *mut u8, layout: Layout) {
        unsafe { System.dealloc(at, layout) }
    }
}

#[global_allocator]
static ALLOCATOR: Counting = Counting;

/// How often half a minute of sound allocates, after the first second.
fn allocations(mut ear: Ear) -> usize {
    ear.later(true);
    let chord = |i: usize| {
        [220.0, 261.6, 329.6]
            .map(|hertz| (i as f64 * hertz * 1.309e-4).sin() as f32 * 0.2)
            .iter()
            .sum()
    };
    let sound: Vec<f32> = (0..48000).map(chord).collect();
    let mut state = State::default();
    let mut before = 0;
    for second in 0..30 {
        if second == 1 {
            before = ALLOCATIONS.with(Cell::get);
        }
        // Every third second is quiet, so that there are several chords and strikes.
        let much = if second % 3 == 0 { 0.0 } else { 1.0 };
        for block in sound.as_chunks::<4800>().0 {
            let mut quiet = [0.0; 4800];
            for (quiet, sample) in quiet.iter_mut().zip(block) {
                *quiet = sample * much;
            }
            ear.beat(Beat {
                at: ear.heard(),
                place: 0,
                meter: 4,
            });
            ear.hear(&quiet);
            ear.at(ear.heard(), &mut state);
            ear.at(ear.heard() - 6 * SECOND, &mut state);
        }
    }
    ear.end();
    ear.restart();
    ALLOCATIONS.with(Cell::get) - before
}

#[test]
fn the_ear_allocates_nothing_while_it_hears() {
    assert_eq!(allocations(Ear::new(48000).unwrap()), 0);
}

#[test]
fn the_ear_with_a_net_allocates_nothing_while_it_hears() {
    let net = Net::new(Arc::new(Model::own()));
    assert_eq!(allocations(Ear::with_net(48000, Box::new(net)).unwrap()), 0);
}
