//! Cuts the sound in a ring into blocks of one length, with the time of each and what is missing
//! before it.

use std::collections::VecDeque;
use std::time::{Duration, Instant};

use crate::clock::{Arrival, Detector, Readings};
use crate::ring::{self, Consumer};

/// Some milliseconds of sound.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Block {
    /// The sample rate. It stays the same for one listener.
    pub rate: u32,
    /// The samples of the first channel, then the ones of the second, and so on. Full scale
    /// is 1.
    pub samples: Vec<f32>,
    /// When the first sample arrived, on `CLOCK_MONOTONIC` in nanoseconds, by PipeWire's clock.
    pub at: u64,
    /// How many frames are missing between this block and the last one, or `None` when it goes
    /// on where that one ended. An unknown number is 0.
    pub lost: Option<u64>,
}

/// Makes blocks of one length from what the ring has.
pub struct Blocks {
    ring: Consumer,
    per_second: u32,
    /// The newest arrivals and their samples. They wait here for the one after them, which can
    /// show that their clock readings are late.
    held: VecDeque<(ring::Block, Vec<f32>)>,
    readings: Readings,
    detector: Detector,
    /// The samples of each channel that aren't in a block yet.
    pending: Vec<Vec<f32>>,
    rate: u32,
    /// When the first pending sample arrived.
    at: u64,
    lost: Option<u64>,
}

impl Blocks {
    pub fn new(ring: Consumer, channels: usize, per_second: u32) -> Self {
        Self {
            ring,
            per_second,
            held: VecDeque::new(),
            readings: Readings::default(),
            detector: Detector::default(),
            pending: vec![Vec::new(); channels],
            rate: 0,
            at: 0,
            lost: None,
        }
    }

    /// Waits for the next block, for at most `limit`. A waker of the ring ends the wait too.
    pub fn next(&mut self, limit: Duration) -> Option<Block> {
        let until = Instant::now() + limit;
        loop {
            while self.take() {}
            if let Some(block) = self.cut() {
                return Some(block);
            }
            if self.ring.is_empty() {
                let left = until.saturating_duration_since(Instant::now());
                self.ring.wait(left);
                // The wait ended for a block, or for something that the caller looks at.
                if self.ring.is_empty() {
                    return None;
                }
            }
        }
    }

    /// Moves arrivals out of the ring, until there is enough for a block. Returns whether to go
    /// on.
    fn take(&mut self) -> bool {
        if self.rate != 0 && self.pending[0].len() >= self.length() {
            return false;
        }
        let mut samples = Vec::new();
        let Some(block) = self.ring.pop(&mut samples) else {
            return false;
        };
        let held = self.held.iter_mut().map(|(block, _)| &mut block.arrival);
        if self
            .readings
            .settle(held, &block.arrival, block.sample_rate)
        {
            while let Some((block, samples)) = self.held.pop_front() {
                self.add(&block.arrival, block.sample_rate, &samples);
                self.readings.pass(&block.arrival);
            }
        }
        self.held.push_back((block, samples));
        true
    }

    /// Adds what arrived in one cycle. What came before a loss is no whole block any more, so it
    /// counts as lost too.
    fn add(&mut self, arrival: &Arrival, rate: u32, samples: &[f32]) {
        let losses = self.detector.observe(arrival, rate);
        if !losses.is_empty() || (self.rate != 0 && self.rate != rate) {
            let missing: u64 = losses.iter().map(|loss| loss.frames).sum();
            let cut_off = self.pending[0].len() as u64;
            self.lost = Some(self.lost.unwrap_or(0) + missing + cut_off);
            self.pending.iter_mut().for_each(Vec::clear);
        }
        self.rate = rate;
        // A cycle starts when its audio has been captured, so the arrival ends at the time of
        // its reading.
        let before = (self.pending[0].len() + arrival.frames as usize) as u64;
        self.at = arrival
            .reading
            .nanoseconds
            .saturating_sub(nanoseconds(before, rate));
        let frames = arrival.frames as usize;
        for (pending, samples) in self.pending.iter_mut().zip(samples.chunks_exact(frames)) {
            pending.extend_from_slice(samples);
        }
    }

    /// The number of frames of a block.
    fn length(&self) -> usize {
        (self.rate / self.per_second).max(1) as usize
    }

    fn cut(&mut self) -> Option<Block> {
        let length = self.length();
        if self.rate == 0 || self.pending[0].len() < length {
            return None;
        }
        let mut samples = Vec::with_capacity(length * self.pending.len());
        for pending in &mut self.pending {
            samples.extend(pending.drain(..length));
        }
        let at = self.at;
        self.at += nanoseconds(length as u64, self.rate);
        Some(Block {
            rate: self.rate,
            samples,
            at,
            lost: self.lost.take(),
        })
    }
}

fn nanoseconds(frames: u64, rate: u32) -> u64 {
    frames * 1_000_000_000 / u64::from(rate)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::clock::{Cause, Reading};
    use crate::ring::Producer;

    const RATE: u32 = 1000;
    const FRAMES: u32 = 30;

    /// Two channels, whose samples have the number of their frame. The second one is negative.
    struct Rig {
        producer: Producer,
        blocks: Blocks,
        position: u64,
        stream: u32,
    }

    impl Rig {
        fn new() -> Self {
            Self::holding(100_000)
        }

        fn holding(samples: usize) -> Self {
            let (producer, consumer) = ring::ring(samples, ring::Unmetered(2)).unwrap();
            Self {
                producer,
                blocks: Blocks::new(consumer, 2, 20),
                position: 0,
                stream: 1,
            }
        }

        /// One cycle arrives.
        fn arrive(&mut self) {
            self.arrive_late(0);
        }

        /// One cycle arrives with the reading of `late` cycles later.
        fn arrive_late(&mut self, late: u64) {
            let numbers = self.position..self.position + u64::from(FRAMES);
            let first: Vec<f32> = numbers.map(|number| number as f32).collect();
            let second: Vec<f32> = first.iter().map(|sample| -sample).collect();
            let position = self.position + late * u64::from(FRAMES);
            let arrival = Arrival {
                connection: 1,
                stream: self.stream,
                cookie: 9,
                reopened: Cause::SignalLost,
                reading: Reading {
                    clock_id: 1,
                    discontinuity: false,
                    position,
                    duration: u64::from(FRAMES),
                    rate: RATE,
                    nanoseconds: nanoseconds(position + u64::from(FRAMES), RATE),
                    overrun: 0,
                },
                frames: FRAMES,
                dropped: 0,
            };
            let tracks = [first, second];
            self.producer.push(arrival, RATE, |track| &tracks[track]);
            self.position += u64::from(FRAMES);
        }

        /// The first number of each block that is there, its time in frames, and its loss.
        fn heard(&mut self) -> Vec<(u64, u64, Option<u64>)> {
            std::iter::from_fn(|| self.blocks.next(Duration::ZERO))
                .map(|block| {
                    let (first, second) = block.samples.split_at(50);
                    let numbers = |sign: f32| (0..50).map(move |n| sign * (first[0] + n as f32));
                    assert!(first.iter().copied().eq(numbers(1.0)), "{first:?}");
                    assert!(second.iter().copied().eq(numbers(-1.0)), "{second:?}");
                    (first[0] as u64, block.at / 1_000_000, block.lost)
                })
                .collect()
        }
    }

    #[test]
    fn blocks_have_one_length_and_the_time_of_their_first_sample() {
        let mut rig = Rig::new();
        (0..8).for_each(|_| rig.arrive());
        let want = [0, 50, 100, 150].map(|at| (at, at, None));
        assert_eq!(rig.heard(), want);
    }

    #[test]
    fn a_reading_that_is_one_cycle_late_is_no_loss() {
        let mut rig = Rig::new();
        for late in [0, 0, 1, 0, 0, 0, 0, 0] {
            rig.arrive_late(late);
        }
        let want = [0, 50, 100, 150].map(|at| (at, at, None));
        assert_eq!(rig.heard(), want);
    }

    #[test]
    fn the_block_after_a_loss_says_how_much_is_missing() {
        let mut rig = Rig::new();
        (0..2).for_each(|_| rig.arrive());
        rig.position += 5 * u64::from(FRAMES);
        (0..3).for_each(|_| rig.arrive());
        // The 10 frames before the loss are in no block.
        assert_eq!(rig.heard(), [(0, 0, None), (210, 210, Some(160))]);
    }

    #[test]
    fn a_reader_that_stops_loses_what_does_not_fit() {
        let mut rig = Rig::holding(4 * 2 * FRAMES as usize);
        (0..9).for_each(|_| rig.arrive());
        let before = rig.heard();
        assert_eq!(before, [(0, 0, None)]);
        (0..4).for_each(|_| rig.arrive());
        let after = rig.heard();
        // The cycles 4 to 8 didn't fit.
        assert_eq!(after[0], (50, 50, None));
        assert_eq!(after[1], (270, 270, Some(170)));
    }

    #[test]
    fn another_stream_is_a_loss() {
        let mut rig = Rig::new();
        (0..2).for_each(|_| rig.arrive());
        rig.stream = 2;
        (0..3).for_each(|_| rig.arrive());
        assert_eq!(rig.heard(), [(0, 0, None), (60, 60, Some(10))]);
    }

    #[test]
    fn a_waker_ends_the_wait() {
        let mut rig = Rig::new();
        rig.blocks.ring.waker().wake();
        let began = Instant::now();
        assert_eq!(rig.blocks.next(Duration::from_secs(60)), None);
        assert!(began.elapsed() < Duration::from_secs(60));
    }
}
