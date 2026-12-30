//! The buffer between PipeWire's realtime thread and the thread that
//! writes files.
//!
//! PipeWire calls the recorder in each cycle of its graph, and the whole
//! graph waits until the call returns. So [`Producer::push`] doesn't
//! allocate, lock, log, or make a system call that can block. A disk that
//! stalls fills the ring, and the frames that don't fit are counted, so
//! that they show up as a gap.

use std::io;
use std::mem::MaybeUninit;
use std::os::fd::OwnedFd;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};

use crate::backlog::Fill;
use crate::clock::Arrival;
use crate::levels::Meter;

/// The samples that the ring holds: 10 seconds of 32 tracks at 48 kHz.
/// Fewer tracks get more time.
const SAMPLES: usize = 10 * 32 * 48_000;

/// How many samples the ring of a session holds. One without tracks has only the
/// clock.
pub fn samples_for(tracks: usize) -> usize {
    if tracks == 0 { 0 } else { SAMPLES }
}

/// The blocks that the ring holds. PipeWire's shortest cycle is 16
/// frames by default, and a graph runs that fast only when a client asks
/// for it. At 64 frames a cycle, this is 10 seconds.
const BLOCKS: usize = 8192;

/// One block's description, which travels beside its samples.
#[derive(Clone, Copy, Debug)]
pub struct Block {
    pub arrival: Arrival,
    pub sample_rate: u32,
}

/// Creates an empty ring whose memory was written once, so the realtime thread
/// never waits for the kernel to supply a page. That wait can be long: the
/// kernel counts the files that the recorder writes toward the memory limit of
/// its pod, and has to free some of that first.
pub fn written<T>(items: usize) -> (rtrb::Producer<T>, rtrb::Consumer<T>) {
    let (mut producer, consumer) = rtrb::RingBuffer::new(items);
    if let Ok(mut chunk) = producer.write_chunk_uninit(items) {
        let (slots, _) = chunk.as_mut_slices();
        slots.fill_with(MaybeUninit::zeroed);
    }
    (producer, consumer)
}

/// Creates a ring for the tracks that `meter` measures.
pub fn ring(samples: usize, meter: Meter) -> io::Result<(Producer, Consumer)> {
    let tracks = meter.tracks();
    let (sample_producer, sample_consumer) = written(samples);
    let (block_producer, block_consumer) = written(BLOCKS);
    let dropped = Arc::new(AtomicU64::new(0));
    let wake = Arc::new(eventfd(0, EventfdFlags::NONBLOCK | EventfdFlags::CLOEXEC)?);
    Ok((
        Producer {
            samples: sample_producer,
            blocks: block_producer,
            tracks,
            dropped: Arc::clone(&dropped),
            dropped_before: 0,
            meter,
            wake: Arc::clone(&wake),
        },
        Consumer {
            samples: sample_consumer,
            blocks: block_consumer,
            tracks,
            dropped,
            dropped_seen: 0,
            wake,
        },
    ))
}

/// The end of the ring that the realtime thread has.
pub struct Producer {
    samples: rtrb::Producer<f32>,
    blocks: rtrb::Producer<Block>,
    tracks: usize,
    /// The frames that didn't fit, since the ring was created.
    dropped: Arc<AtomicU64>,
    /// The part of `dropped` that no block has reported yet.
    dropped_before: u64,
    meter: Meter,
    wake: Arc<OwnedFd>,
}

impl Producer {
    /// Adds one block, or drops it when the ring is full. `track` returns
    /// the samples of one track, and each must have `arrival.frames` of
    /// them. The ring sets `arrival.dropped`.
    pub fn push<'a>(
        &mut self,
        mut arrival: Arrival,
        sample_rate: u32,
        mut track: impl FnMut(usize) -> &'a [f32],
    ) {
        // This comes before the check for space, so the levels keep moving
        // while a slow disk makes the ring drop audio.
        self.meter.measure(&mut track);
        let frames = arrival.frames as usize;
        if self.samples.slots() < frames * self.tracks || self.blocks.is_full() {
            self.drop_frames(u64::from(arrival.frames));
            return;
        }
        for index in 0..self.tracks {
            // The check above proves that the samples fit.
            let _ = self.samples.push_entire_slice(track(index));
        }
        arrival.dropped = std::mem::take(&mut self.dropped_before);
        let _ = self.blocks.push(Block {
            arrival,
            sample_rate,
        });
        // The write can't block, because the descriptor is nonblocking.
        // It fails only when the counter is full, and then the reader is
        // already awake.
        let _ = rustix::io::write(&*self.wake, &1u64.to_ne_bytes());
    }

    /// Counts frames that arrived and couldn't be kept.
    pub fn drop_frames(&mut self, frames: u64) {
        self.dropped_before += frames;
        self.dropped.fetch_add(frames, Ordering::Relaxed);
    }
}

/// The end of the ring that the writer's thread has.
pub struct Consumer {
    samples: rtrb::Consumer<f32>,
    blocks: rtrb::Consumer<Block>,
    tracks: usize,
    dropped: Arc<AtomicU64>,
    dropped_seen: u64,
    wake: Arc<OwnedFd>,
}

impl Consumer {
    /// Takes the oldest block, and puts its samples in `samples`: the
    /// frames of the first track, then of the second, and so on.
    pub fn pop(&mut self, samples: &mut Vec<f32>) -> Option<Block> {
        let block = self.blocks.pop().ok()?;
        self.dropped_seen += block.arrival.dropped;
        samples.resize(block.arrival.frames as usize * self.tracks, 0.0);
        // The producer adds the samples before the block, so they're here.
        let _ = self.samples.pop_entire_slice(samples);
        Some(block)
    }

    /// How full the ring is now, and what it has dropped so far, including
    /// what no block has reported yet.
    pub fn fill(&self) -> Fill {
        let part = |used: usize, all: usize| used as f64 / all.max(1) as f64;
        let samples = self.samples.slots();
        Fill {
            used: part(samples, self.samples.buffer().capacity())
                .max(part(self.blocks.slots(), BLOCKS)),
            frames: (samples / self.tracks.max(1)) as u64,
            dropped: self.dropped.load(Ordering::Relaxed),
        }
    }

    pub fn is_empty(&self) -> bool {
        self.blocks.is_empty()
    }

    /// The frames that were dropped after the last block. The count is
    /// final once the stream has ended and the ring is empty.
    pub fn dropped_after_last(&self) -> u64 {
        self.dropped.load(Ordering::Relaxed) - self.dropped_seen
    }

    /// Returns something that ends another thread's wait for a block.
    pub fn waker(&self) -> Waker {
        Waker(Arc::clone(&self.wake))
    }

    /// Waits until a block arrives, a [`Waker`] is used, or the time is
    /// over.
    pub fn wait(&self, limit: Duration) {
        let mut ready = [PollFd::new(&*self.wake, PollFlags::IN)];
        let limit = Timespec::try_from(limit).ok();
        // A signal can end the wait early, and the caller then finds
        // nothing to do and waits again.
        let _ = poll(&mut ready, limit.as_ref());
        let _ = rustix::io::read(&*self.wake, &mut [0u8; 8]);
    }
}

/// Wakes the writer's thread to look at something besides the ring.
#[derive(Clone)]
pub struct Waker(Arc<OwnedFd>);

impl Waker {
    pub fn wake(&self) {
        let _ = rustix::io::write(&*self.0, &1u64.to_ne_bytes());
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::clock::Reading;
    use crate::gaps::Cause;
    use crate::levels::Levels;
    use crate::realtime::assert_waits_for_no_memory;
    use std::time::Instant;

    fn arrival(position: u64) -> Arrival {
        Arrival {
            connection: 1,
            stream: 1,
            cookie: 9,
            reopened: Cause::SignalLost,
            reading: Reading {
                clock_id: 1,
                discontinuity: false,
                position,
                duration: 3,
                rate: 48_000,
                nanoseconds: 0,
                overrun: 0,
            },
            frames: 3,
            dropped: 0,
        }
    }

    fn push(producer: &mut Producer, position: u64) {
        let first = [position as f32; 3];
        let second = [-(position as f32); 3];
        producer.push(arrival(position), 48_000, |track| [&first, &second][track]);
    }

    /// The position, the dropped frames, and the samples of the next
    /// block.
    fn pop(consumer: &mut Consumer) -> Option<(u64, u64, Vec<f32>)> {
        let mut samples = Vec::new();
        let arrival = consumer.pop(&mut samples)?.arrival;
        Some((arrival.reading.position, arrival.dropped, samples))
    }

    #[test]
    fn blocks_come_out_whole_and_in_order_across_the_end_of_the_buffer() {
        // Two blocks fit, and a third wraps around the end.
        let (mut producer, mut consumer) = ring(15, Levels::new(2).meter()).unwrap();
        for position in 1..20 {
            push(&mut producer, position);
            let p = position as f32;
            let samples = vec![p, p, p, -p, -p, -p];
            assert_eq!(pop(&mut consumer), Some((position, 0, samples)));
        }
        assert_eq!(pop(&mut consumer), None);
    }

    #[test]
    fn a_push_never_allocates_or_waits_for_a_page_also_when_the_ring_is_full() {
        let blocks = BLOCKS as u64;
        // The memory for the blocks is full before the one for the samples.
        let (mut producer, _consumer) = ring(8 * BLOCKS, Levels::new(2).meter()).unwrap();
        push(&mut producer, 0);
        assert_waits_for_no_memory(|| {
            (1..blocks + 100).for_each(|at| push(&mut producer, at));
        });
        assert_eq!(producer.dropped_before, 3 * 100);
    }

    #[test]
    fn a_ring_without_tracks_has_the_clock_of_each_block() {
        let (mut producer, mut consumer) = ring(samples_for(0), Levels::new(0).meter()).unwrap();
        for position in 1..=3 {
            producer.push(arrival(position), 48_000, |_| &[]);
        }
        assert_eq!((consumer.fill().frames, consumer.fill().dropped), (0, 0));
        for position in 1..=3 {
            assert_eq!(pop(&mut consumer), Some((position, 0, vec![])));
        }
        assert_eq!(pop(&mut consumer), None);
    }

    #[test]
    fn the_block_after_a_full_ring_says_how_many_frames_were_dropped() {
        let (mut producer, mut consumer) = ring(12, Levels::new(2).meter()).unwrap();
        for position in 1..=5 {
            push(&mut producer, position);
        }
        let dropped = |block: Option<(u64, u64, _)>| block.map(|(p, dropped, _)| (p, dropped));
        assert_eq!(dropped(pop(&mut consumer)), Some((1, 0)));
        push(&mut producer, 6);
        assert_eq!(dropped(pop(&mut consumer)), Some((2, 0)));
        assert_eq!(dropped(pop(&mut consumer)), Some((6, 9)));
        assert_eq!(consumer.dropped_after_last(), 0);
    }

    #[test]
    fn the_levels_show_a_block_that_does_not_fit() {
        let levels = Levels::new(2);
        let (mut producer, _consumer) = ring(6, levels.meter()).unwrap();
        push(&mut producer, 1);
        let reader = levels.join();
        push(&mut producer, 2);
        let running = std::thread::spawn({
            let levels = levels.clone();
            move || levels.run()
        });
        // Twice the full scale is 6 dB above it.
        assert_eq!(reader.next().unwrap().peaks, [6.0, 6.0]);
        levels.close();
        running.join().unwrap();
    }

    #[test]
    fn frames_dropped_after_the_last_block_are_counted() {
        let (mut producer, mut consumer) = ring(6, Levels::new(2).meter()).unwrap();
        push(&mut producer, 1);
        push(&mut producer, 2);
        push(&mut producer, 3);
        pop(&mut consumer).unwrap();
        assert_eq!(consumer.dropped_after_last(), 6);
    }

    #[test]
    fn a_block_or_a_waker_ends_the_wait() {
        let (mut producer, consumer) = ring(12, Levels::new(2).meter()).unwrap();
        let limit = Duration::from_secs(60);
        let started = Instant::now();
        push(&mut producer, 1);
        consumer.wait(limit);
        consumer.waker().wake();
        consumer.wait(limit);
        assert!(started.elapsed() < limit);
        // Both events were consumed, so this wait reaches its limit.
        consumer.wait(Duration::ZERO);
    }
}
