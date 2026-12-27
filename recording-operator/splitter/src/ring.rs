//! The rings between PipeWire's realtime thread and the feeder's.
//!
//! PipeWire calls the splitter in each cycle of its graph, and the whole
//! graph waits until the call returns. So the realtime ends of these rings
//! don't allocate, lock, log, or make a system call that can block.

use std::io;
use std::os::fd::OwnedFd;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use rustix::event::{EventfdFlags, PollFd, PollFlags, Timespec, eventfd, poll};

/// The blocks that a ring holds. PipeWire's shortest cycle is 16 frames by
/// default, which gives a second at 48 kHz, and its usual ones are much
/// longer.
const BLOCKS: usize = 4096;

/// PipeWire's clock at the start of a cycle.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Reading {
    pub clock_id: u32,
    /// The frames since the clock started.
    pub position: u64,
    pub rate: u32,
    /// `CLOCK_MONOTONIC` at that position.
    pub nanoseconds: u64,
}

/// What travels beside the samples of a block.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Block {
    pub reading: Reading,
    pub frames: u32,
}

/// Memory for samples. It's written once here, so the realtime thread never
/// waits for the kernel to supply a page.
fn samples(count: usize) -> (rtrb::Producer<f32>, rtrb::Consumer<f32>) {
    let (mut producer, mut consumer) = rtrb::RingBuffer::new(count);
    if let Ok(chunk) = producer.write_chunk(count) {
        chunk.commit_all();
    }
    if let Ok(chunk) = consumer.read_chunk(count) {
        chunk.commit_all();
    }
    (producer, consumer)
}

/// Creates the ring for the song that comes from the phone, with a left and
/// a right sample in each frame.
pub fn inlet(frames: usize) -> io::Result<(InletWriter, InletReader)> {
    let (sample_producer, sample_consumer) = samples(2 * frames);
    let (block_producer, block_consumer) = rtrb::RingBuffer::new(BLOCKS);
    let wake = Arc::new(eventfd(0, EventfdFlags::NONBLOCK | EventfdFlags::CLOEXEC)?);
    Ok((
        InletWriter {
            samples: sample_producer,
            blocks: block_producer,
            wake: Arc::clone(&wake),
        },
        InletReader {
            samples: sample_consumer,
            blocks: block_consumer,
            wake,
        },
    ))
}

/// The realtime end.
pub struct InletWriter {
    samples: rtrb::Producer<f32>,
    blocks: rtrb::Producer<Block>,
    wake: Arc<OwnedFd>,
}

impl InletWriter {
    /// Adds a block. When there's no space, the block is lost, and the clock
    /// of the next one shows it.
    pub fn push(&mut self, reading: Reading, left: &[f32], right: &[f32]) {
        let frames = left.len().min(right.len());
        if self.blocks.is_full() {
            return;
        }
        let Ok(chunk) = self.samples.write_chunk_uninit(2 * frames) else {
            return;
        };
        chunk.fill_from_iter(left.iter().zip(right).flat_map(|(l, r)| [*l, *r]));
        let _ = self.blocks.push(Block {
            reading,
            frames: frames as u32,
        });
        // The write can't block, because the descriptor is nonblocking. It
        // fails only when the feeder is already awake.
        let _ = rustix::io::write(&*self.wake, &1u64.to_ne_bytes());
    }
}

/// The feeder's end.
pub struct InletReader {
    samples: rtrb::Consumer<f32>,
    blocks: rtrb::Consumer<Block>,
    wake: Arc<OwnedFd>,
}

impl InletReader {
    pub fn pop(&mut self, samples: &mut Vec<f32>) -> Option<Block> {
        let block = self.blocks.pop().ok()?;
        samples.resize(2 * block.frames as usize, 0.0);
        // The samples were added before the block, so they're here.
        let _ = self.samples.pop_entire_slice(samples);
        Some(block)
    }

    /// Waits until a block arrives or the time is over.
    pub fn wait(&self, limit: Duration) {
        let mut ready = [PollFd::new(&*self.wake, PollFlags::IN)];
        let limit = Timespec::try_from(limit).ok();
        // A signal can end the wait early, and the caller then waits again.
        let _ = poll(&mut ready, limit.as_ref());
        let _ = rustix::io::read(&*self.wake, &mut [0u8; 8]);
    }
}

/// Consecutive frames, and the position of the first one.
#[derive(Clone, Copy)]
struct Piece {
    at: u64,
    frames: usize,
}

/// Creates a ring for what goes out.
pub fn outlet(channels: usize, frames: usize) -> (OutletWriter, OutletReader) {
    let (sample_producer, sample_consumer) = samples(channels * frames);
    let (piece_producer, piece_consumer) = rtrb::RingBuffer::new(BLOCKS);
    let jumps = Arc::<AtomicU64>::default();
    (
        OutletWriter {
            channels,
            samples: sample_producer,
            pieces: piece_producer,
            jumps: Arc::clone(&jumps),
        },
        OutletReader {
            channels,
            samples: sample_consumer,
            pieces: piece_consumer,
            rest: None,
            is_primed: false,
            jumps,
        },
    )
}

/// The feeder's end.
pub struct OutletWriter {
    channels: usize,
    samples: rtrb::Producer<f32>,
    pieces: rtrb::Producer<Piece>,
    jumps: Arc<AtomicU64>,
}

impl OutletWriter {
    /// How many times the sound stopped or jumped, because the ring was empty
    /// or had too much.
    pub fn jumps(&self) -> u64 {
        self.jumps.load(Ordering::Relaxed)
    }

    /// Adds frames whose first one has the position `at`. When nobody takes
    /// them, they are lost.
    pub fn push(&mut self, at: u64, samples: &[f32]) {
        if self.samples.slots() < samples.len() || self.pieces.is_full() {
            return;
        }
        let _ = self.samples.push_entire_slice(samples);
        let frames = samples.len() / self.channels;
        let _ = self.pieces.push(Piece { at, frames });
    }
}

/// The realtime end.
pub struct OutletReader {
    channels: usize,
    samples: rtrb::Consumer<f32>,
    pieces: rtrb::Consumer<Piece>,
    /// What is left of the oldest piece.
    rest: Option<Piece>,
    is_primed: bool,
    jumps: Arc<AtomicU64>,
}

impl OutletReader {
    pub fn channels(&self) -> usize {
        self.channels
    }

    fn piece(&mut self) -> Option<Piece> {
        if self.rest.is_none() {
            self.rest = self.pieces.pop().ok();
        }
        self.rest
    }

    /// Removes the next frames of the oldest piece, and passes them to
    /// `put`, in one or two parts.
    fn take(&mut self, frames: usize, mut put: impl FnMut(usize, &[f32])) {
        let Some(piece) = self.rest else {
            return;
        };
        let frames = frames.min(piece.frames);
        if let Ok(chunk) = self.samples.read_chunk(frames * self.channels) {
            let (first, second) = chunk.as_slices();
            put(0, first);
            put(first.len() / self.channels, second);
            chunk.commit_all();
        }
        self.rest = (frames < piece.frames).then(|| Piece {
            at: piece.at + frames as u64,
            frames: piece.frames - frames,
        });
    }

    /// Drops everything, and waits for a new cushion.
    pub fn clear(&mut self) {
        while let Some(piece) = self.piece() {
            self.take(piece.frames, |_, _| {});
        }
        self.is_primed = false;
    }

    /// Passes the frames with the positions from `at` on to `put`, each part
    /// with the number of frames before it. Older ones are dropped, and
    /// where there are none, `put` isn't called. A position more than
    /// `farthest` later is of another clock, and is dropped too.
    pub fn pull_at(
        &mut self,
        at: u64,
        frames: usize,
        farthest: u64,
        mut put: impl FnMut(usize, &[f32]),
    ) {
        while let Some(piece) = self.piece() {
            if piece.at > at + farthest {
                self.take(piece.frames, |_, _| {});
            } else if piece.at < at {
                self.take((at - piece.at).min(piece.frames as u64) as usize, |_, _| {});
            } else if piece.at >= at + frames as u64 {
                return;
            } else {
                let before = (piece.at - at) as usize;
                self.take(frames - before, |done, part| put(before + done, part));
            }
        }
    }

    /// Passes the next frames to `put`, whatever their positions are, and
    /// returns the position of the first one.
    ///
    /// The other end works on another clock's cycles, so the ring keeps
    /// about `cushion` frames. It starts with that many, and after it was
    /// empty it starts again. When it has more than twice as many, it
    /// drops all of them and starts again too.
    pub fn pull_next(
        &mut self,
        frames: usize,
        cushion: usize,
        mut put: impl FnMut(usize, &[f32]),
    ) -> Option<u64> {
        let filled = self.samples.slots() / self.channels;
        if filled
            < if self.is_primed {
                frames
            } else {
                cushion.max(frames)
            }
        {
            if self.is_primed {
                self.jumps.fetch_add(1, Ordering::Relaxed);
            }
            self.is_primed = false;
            return None;
        }
        if filled > 2 * cushion.max(frames) {
            // Nobody took the sound for a while, so it's old. It can even
            // have a part that is out now.
            if self.is_primed {
                self.jumps.fetch_add(1, Ordering::Relaxed);
            }
            self.clear();
            return None;
        }
        if !self.is_primed {
            let mut extra = filled - cushion.max(frames);
            while extra > 0
                && let Some(piece) = self.piece()
            {
                let count = extra.min(piece.frames);
                self.take(count, |_, _| {});
                extra -= count;
            }
        }
        self.is_primed = true;
        let first = self.piece()?.at;
        let mut done = 0;
        while done < frames
            && let Some(piece) = self.piece()
        {
            let count = piece.frames.min(frames - done);
            self.take(count, |before, part| put(done + before, part));
            done += count;
        }
        Some(first)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Instant;

    fn reading(position: u64) -> Reading {
        Reading {
            position,
            rate: 48_000,
            ..Reading::default()
        }
    }

    #[test]
    fn the_song_comes_out_with_its_clock_and_ends_the_wait() {
        let (mut writer, mut reader) = inlet(5).unwrap();
        let mut samples = Vec::new();
        let started = Instant::now();
        for position in 1..9 {
            writer.push(reading(position), &[1.0, 2.0], &[-1.0, -2.0]);
            reader.wait(Duration::from_secs(60));
            let block = reader.pop(&mut samples).unwrap();
            assert_eq!((block.reading, block.frames), (reading(position), 2));
            assert_eq!(samples, [1.0, -1.0, 2.0, -2.0]);
        }
        assert!(started.elapsed() < Duration::from_secs(60));
        reader.wait(Duration::ZERO);
        assert_eq!(reader.pop(&mut samples), None);
    }

    #[test]
    fn a_block_without_space_is_lost_whole() {
        let (mut writer, mut reader) = inlet(3).unwrap();
        writer.push(reading(0), &[1.0; 2], &[1.0; 2]);
        writer.push(reading(2), &[2.0; 2], &[2.0; 2]);
        let mut samples = Vec::new();
        assert_eq!(reader.pop(&mut samples).unwrap().reading, reading(0));
        assert_eq!(reader.pop(&mut samples), None);
    }

    /// Pieces of a stereo sound whose samples are the frames' positions.
    fn filled(pieces: &[(u64, usize)]) -> (OutletWriter, OutletReader) {
        let (mut writer, reader) = outlet(2, 100);
        for (at, frames) in pieces {
            push(&mut writer, *at, *frames);
        }
        (writer, reader)
    }

    fn push(writer: &mut OutletWriter, at: u64, frames: usize) {
        let samples: Vec<f32> = (at..at + frames as u64)
            .flat_map(|frame| [frame as f32, -(frame as f32)])
            .collect();
        writer.push(at, &samples);
    }

    fn at(reader: &mut OutletReader, at: u64) -> [f32; 4] {
        let mut frames = [0.0; 4];
        reader.pull_at(at, 4, 1_000, |done, part| {
            for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                frames[done + index] = frame[0];
            }
        });
        frames
    }

    fn next(reader: &mut OutletReader, cushion: usize) -> (Option<u64>, [f32; 4]) {
        let mut frames = [0.0; 4];
        let first = reader.pull_next(4, cushion, |done, part| {
            for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                frames[done + index] = frame[0];
            }
        });
        (first, frames)
    }

    #[test]
    fn each_frame_goes_out_at_its_position() {
        let (_writer, mut reader) = filled(&[(10, 3), (13, 5), (20, 3)]);
        assert_eq!(at(&mut reader, 4), [0.0; 4]);
        assert_eq!(at(&mut reader, 8), [0.0, 0.0, 10.0, 11.0]);
        assert_eq!(at(&mut reader, 12), [12.0, 13.0, 14.0, 15.0]);
        // A cycle was missed, and what belonged there is gone.
        assert_eq!(at(&mut reader, 17), [17.0, 0.0, 0.0, 20.0]);
        assert_eq!(at(&mut reader, 21), [21.0, 22.0, 0.0, 0.0]);
    }

    #[test]
    fn frames_of_another_clock_are_dropped() {
        let (_writer, mut reader) = filled(&[(5_000, 8), (100, 4)]);
        assert_eq!(at(&mut reader, 100), [100.0, 101.0, 102.0, 103.0]);
    }

    #[test]
    fn the_player_starts_with_a_cushion_and_starts_again_after_an_empty_ring() {
        let (mut writer, mut reader) = filled(&[(0, 5)]);
        assert_eq!(next(&mut reader, 8), (None, [0.0; 4]));
        push(&mut writer, 5, 6);
        // Three of the eleven frames are more than the cushion.
        assert_eq!(next(&mut reader, 8), (Some(3), [3.0, 4.0, 5.0, 6.0]));
        assert_eq!(next(&mut reader, 8), (Some(7), [7.0, 8.0, 9.0, 10.0]));
        assert_eq!(next(&mut reader, 8).0, None);
        push(&mut writer, 11, 7);
        assert_eq!(next(&mut reader, 8).0, None);
        push(&mut writer, 18, 1);
        assert_eq!(next(&mut reader, 8).0, Some(11));
    }

    #[test]
    fn a_ring_that_fills_up_drops_its_frames_and_starts_again() {
        let (mut writer, mut reader) = filled(&[(0, 8)]);
        assert_eq!(next(&mut reader, 8).0, Some(0));
        push(&mut writer, 8, 20);
        assert_eq!(next(&mut reader, 8).0, None);
        assert_eq!(writer.jumps(), 1);
        push(&mut writer, 28, 8);
        // Without space, what comes last is lost.
        push(&mut writer, 36, 97);
        assert_eq!(next(&mut reader, 8).0, Some(28));
        assert_eq!(next(&mut reader, 8).0, Some(32));
        assert_eq!(next(&mut reader, 8).0, None);
        assert_eq!(writer.jumps(), 2);
    }

    #[test]
    fn what_waited_while_the_sink_was_gone_is_never_played() {
        let (mut writer, mut reader) = filled(&[(0, 8)]);
        assert_eq!(next(&mut reader, 8).0, Some(0));
        for piece in 2..1_000 {
            push(&mut writer, 4 * piece, 4);
        }
        assert_eq!(next(&mut reader, 8), (None, [0.0; 4]));
        push(&mut writer, 4_000, 8);
        assert_eq!(next(&mut reader, 8).0, Some(4_000));
    }
}
