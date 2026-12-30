//! The sound between the mixdown's thread and PipeWire's realtime thread.
//!
//! The tape holds what goes out next, up to a fraction of a second ahead. So
//! a busy machine can hold up the mixdown for that long and nobody hears it.
//! The mixdown can still change what the Sink didn't take yet, so a key is
//! heard after a cycle or two and not after the whole tape. A queue can't do
//! that.
//!
//! Every frame has a number, which counts what the Sink took since the
//! program started.

use std::io;
use std::os::fd::OwnedFd;
use std::sync::Arc;
use std::sync::atomic::{AtomicU32, AtomicU64, Ordering};
use std::time::Duration;

use playback::client::{Cycle, Reading, Tap, fill};
use playback::pipewire::stream::Stream;
use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};

use crate::ring::written;

/// The frames that the tape has space for: a third of a second at 384 kHz.
const FRAMES: usize = 1 << 17;

/// The cycles that the mixdown can be behind before it misses one.
const CYCLES: usize = 4096;

/// A left and a right sample.
pub type Frame = [f32; 2];

/// Ends the wait of the mixdown's thread.
#[derive(Clone)]
pub struct Bell(Arc<OwnedFd>);

impl Bell {
    pub fn new() -> io::Result<Self> {
        let flags = EventfdFlags::NONBLOCK | EventfdFlags::CLOEXEC;
        Ok(Self(Arc::new(eventfd(0, flags)?)))
    }

    pub fn ring(&self) {
        // The write can't block, because the descriptor is nonblocking. It
        // fails only when the bell has rung already.
        let _ = rustix::io::write(&*self.0, &1u64.to_ne_bytes());
    }

    /// Waits until the bell rings or the time is over.
    pub fn wait(&self, limit: Duration) {
        let mut ready = [PollFd::new(&*self.0, PollFlags::IN)];
        let limit = Timespec::try_from(limit).ok();
        // A signal can end the wait early, and the caller then waits again.
        let _ = poll(&mut ready, limit.as_ref());
        let _ = rustix::io::read(&*self.0, &mut [0u8; 8]);
    }
}

/// One cycle in which the Sink took frames.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Played {
    /// The number of the first frame.
    pub frame: u64,
    pub frames: u32,
    /// How many of them weren't on the tape in time, at the end of the cycle.
    pub late: u32,
    /// How many streams there were before this one.
    pub stream: u32,
    /// The frames that PipeWire's own converter holds back.
    pub buffered: u64,
    pub reading: Reading,
}

struct Shared {
    /// Two samples in each, so that a frame is never half old and half new.
    frames: Box<[AtomicU64]>,
    /// The first frame that isn't written yet.
    filled: AtomicU64,
    /// The first frame that the Sink didn't take yet.
    taken: AtomicU64,
    /// The length of the Sink's cycle.
    cycle: AtomicU32,
}

impl Shared {
    fn slot(&self, frame: u64) -> &AtomicU64 {
        &self.frames[frame as usize % FRAMES]
    }
}

/// The mixdown's end.
pub struct Tape {
    shared: Arc<Shared>,
    played: rtrb::Consumer<Played>,
}

/// The realtime end, which plays on one or two channels of the Sink.
pub struct Reel {
    shared: Arc<Shared>,
    played: rtrb::Producer<Played>,
    bell: Bell,
    left: usize,
    right: usize,
    stream: u32,
}

/// Creates a tape. The channels count from 0.
pub fn tape(left: u32, right: u32, bell: Bell) -> (Tape, Reel) {
    let shared = Arc::new(Shared {
        // Writing the memory here means that the realtime thread never waits
        // for the kernel to supply a page.
        frames: (0..FRAMES).map(|_| AtomicU64::new(0)).collect(),
        filled: AtomicU64::new(0),
        taken: AtomicU64::new(0),
        cycle: AtomicU32::new(0),
    });
    for slot in &shared.frames {
        slot.store(silent(), Ordering::Relaxed);
    }
    let (producer, consumer) = written(CYCLES);
    (
        Tape {
            shared: Arc::clone(&shared),
            played: consumer,
        },
        Reel {
            shared,
            played: producer,
            bell,
            left: left as usize,
            right: right as usize,
            stream: 0,
        },
    )
}

/// Not zero, whose pages the kernel may supply only at the first write.
fn silent() -> u64 {
    pack([-0.0, 0.0])
}

fn pack([left, right]: Frame) -> u64 {
    u64::from(left.to_bits()) << 32 | u64::from(right.to_bits())
}

fn unpack(both: u64) -> Frame {
    [
        f32::from_bits((both >> 32) as u32),
        f32::from_bits(both as u32),
    ]
}

impl Tape {
    pub fn next_cycle(&mut self) -> Option<Played> {
        self.played.pop().ok()
    }

    /// The first frame that the Sink didn't take yet.
    pub fn taken(&self) -> u64 {
        self.shared.taken.load(Ordering::Acquire)
    }

    /// The length of the Sink's last cycle, or 0 before the first one.
    pub fn cycle(&self) -> u64 {
        u64::from(self.shared.cycle.load(Ordering::Relaxed))
    }

    /// The first frame that isn't written yet.
    pub fn filled(&self) -> u64 {
        self.shared.filled.load(Ordering::Relaxed)
    }

    /// The most frames that can be ahead of the Sink.
    pub const MOST: u64 = FRAMES as u64 / 2;

    /// Writes frames from `at` on, over older ones or after them.
    pub fn write(&self, at: u64, frames: &[Frame]) {
        for (index, frame) in frames.iter().enumerate() {
            let slot = self.shared.slot(at + index as u64);
            slot.store(pack(*frame), Ordering::Relaxed);
        }
        let end = at + frames.len() as u64;
        self.shared
            .filled
            .store(end.max(self.filled()), Ordering::Release);
    }
}

impl Reel {
    /// Passes the next frames to `put`, and returns how many weren't there.
    /// The place moves on all the same: what is late is never played.
    fn take(&self, frames: usize, mut put: impl FnMut(usize, Frame)) -> usize {
        let shared = &*self.shared;
        let first = shared.taken.load(Ordering::Relaxed);
        let filled = shared.filled.load(Ordering::Acquire);
        let there = (filled.saturating_sub(first) as usize).min(frames);
        for index in 0..there {
            let slot = shared.slot(first + index as u64);
            put(index, unpack(slot.load(Ordering::Relaxed)));
        }
        shared.taken.store(first + frames as u64, Ordering::Release);
        frames - there
    }

    /// Passes the frames of one cycle to `put`, and tells the mixdown of it.
    fn cycle(
        &mut self,
        frames: usize,
        buffered: u64,
        reading: Reading,
        put: impl FnMut(usize, Frame),
    ) {
        let frame = self.shared.taken.load(Ordering::Relaxed);
        let late = self.take(frames, put);
        self.shared.cycle.store(frames as u32, Ordering::Relaxed);
        // Without space, the mixdown is stuck, and this one is old by the time
        // that it reads it.
        let _ = self.played.push(Played {
            frame,
            frames: frames as u32,
            late: late as u32,
            stream: self.stream,
            buffered,
            reading,
        });
    }
}

impl Tap for Reel {
    fn begin(&mut self) {
        self.stream += 1;
    }

    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        let buffered = stream.time().map_or(0, |time| time.as_raw().buffered);
        let (left, right) = (self.left, self.right);
        fill(stream, |frames, channels| {
            let Some(reading) = cycle.reading else {
                return;
            };
            if !cycle.is_linked || frames == 0 || left.max(right) >= channels.len() {
                return;
            }
            self.cycle(frames, buffered, reading, |index, sample| {
                if left == right {
                    channels[left][index] = (sample[0] + sample[1]) * 0.5;
                } else {
                    channels[left][index] = sample[0];
                    channels[right][index] = sample[1];
                }
            });
        });
        self.bell.ring();
    }
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;
    use crate::realtime::assert_waits_for_no_memory;

    impl Reel {
        /// One cycle of a Sink, without PipeWire.
        pub fn play(&mut self, frames: usize, reading: Reading) -> Vec<Frame> {
            let mut out = vec![[0.0; 2]; frames];
            self.cycle(frames, 0, reading, |index, sample| out[index] = sample);
            self.bell.ring();
            out
        }
    }

    fn numbered(from: u64, count: u64) -> Vec<Frame> {
        (from..from + count)
            .map(|frame| [frame as f32, -(frame as f32)])
            .collect()
    }

    #[test]
    fn frames_go_out_in_order_and_can_change_until_then() {
        let (mut tape, mut reel) = tape(0, 1, Bell::new().unwrap());
        tape.write(0, &numbered(0, 300));
        assert_eq!(reel.play(100, Reading::default()), numbered(0, 100));
        tape.write(150, &numbered(5_000, 50));
        let next = reel.play(200, Reading::default());
        assert_eq!(next[..50], numbered(100, 50));
        assert_eq!(next[50..100], numbered(5_000, 50));
        assert_eq!(next[100..], numbered(200, 100));
        assert_eq!((tape.taken(), tape.filled(), tape.cycle()), (300, 300, 200));
        assert_eq!(tape.next_cycle().unwrap().frame, 0);
        assert_eq!(tape.next_cycle().unwrap().frame, 100);
        assert_eq!(tape.next_cycle(), None);
    }

    #[test]
    fn what_is_late_is_never_played() {
        let (mut tape, mut reel) = tape(0, 1, Bell::new().unwrap());
        tape.write(0, &numbered(0, 60));
        let out = reel.play(100, Reading::default());
        assert_eq!(out[59], [59.0, -59.0]);
        assert_eq!(out[60..], [[0.0; 2]; 40]);
        assert_eq!(tape.next_cycle().unwrap().late, 40);
        tape.write(60, &numbered(60, 140));
        assert_eq!(reel.play(100, Reading::default()), numbered(100, 100));
    }

    #[test]
    fn a_cycle_never_allocates_or_waits_for_a_page_also_when_nothing_is_there() {
        let (mut tape, mut reel) = tape(0, 1, Bell::new().unwrap());
        tape.write(0, &numbered(0, 1_000));
        let mut out = [[0.0; 2]; 64];
        let mut cycles = |count| {
            for _ in 0..count {
                reel.cycle(64, 0, Reading::default(), |index, frame| out[index] = frame);
                reel.bell.ring();
            }
        };
        cycles(1);
        // The mixdown reads none of them, so there is no space for the last.
        assert_waits_for_no_memory(|| cycles(CYCLES + 9));
        assert_eq!(std::iter::from_fn(|| tape.next_cycle()).count(), CYCLES);
    }

    #[test]
    fn the_bell_ends_the_wait() {
        let bell = Bell::new().unwrap();
        let started = std::time::Instant::now();
        bell.ring();
        bell.wait(Duration::from_secs(60));
        assert!(started.elapsed() < Duration::from_secs(60));
        bell.wait(Duration::ZERO);
    }
}
