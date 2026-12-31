//! Chosen channels of a Source, for a program that works with the sound while it plays.

use std::io;
use std::time::Duration;

use crate::blocks::{Block, Blocks};
use crate::capture::{Capture, Does, Link, Program, Scheduling, Status, Target};
use crate::ring::{self, Consumer, Unmetered, Waker};

/// How many samples of each channel wait for a reader that is late: 4 seconds at 48 kHz, and 1
/// second at 192 kHz.
const HELD: usize = 192_000;

/// What to hear.
#[derive(Clone, Debug)]
pub struct Wish {
    pub program: Program,
    /// The name of the Source's node.
    pub node: String,
    /// The channels, from 0, in the order in which a block has them.
    pub channels: Vec<u32>,
    /// How many blocks a second of sound has.
    pub blocks_per_second: u32,
}

/// Hears a Source until it's dropped.
///
/// The graph of PipeWire doesn't wait for it, whatever the program does.
pub struct Listener {
    capture: Option<Capture>,
    status: Status,
    waker: Waker,
    blocks: Blocks,
}

impl Listener {
    pub fn start(wish: Wish) -> io::Result<Self> {
        let channels = wish.channels.len();
        let (producer, consumer) = ring::ring(HELD * channels, Unmetered(channels))?;
        let status = Status::new(wish.program.name, consumer.waker());
        let target = Target {
            program: wish.program,
            scheduling: Scheduling::Asynchronous,
            node: wish.node,
            channels: wish.channels,
            sample_rate: None,
            // A mixer that is off has no node.
            comes_and_goes: true,
            does: Does::Capture,
        };
        let capture = Capture::start(target, producer, status.clone())?;
        let mut listener = Self::of_ring(consumer, status, channels, wish.blocks_per_second);
        listener.capture = Some(capture);
        Ok(listener)
    }

    /// Hears what somebody else puts into a ring, such as a test.
    pub fn of_ring(
        ring: Consumer,
        status: Status,
        channels: usize,
        blocks_per_second: u32,
    ) -> Self {
        Self {
            capture: None,
            status,
            waker: ring.waker(),
            blocks: Blocks::new(ring, channels, blocks_per_second),
        }
    }

    /// Waits for the next block. Returns `None` when there is none after `limit`, when the link
    /// changed, or when a [`Waker`] was used.
    pub fn next(&mut self, limit: Duration) -> Option<Block> {
        self.blocks.next(limit)
    }

    /// Whether the sound arrives, and otherwise what is missing.
    pub fn link(&self) -> Link {
        self.status.get()
    }

    /// Returns something that ends the wait of [`next`](Self::next).
    pub fn waker(&self) -> Waker {
        self.waker.clone()
    }
}

impl Drop for Listener {
    fn drop(&mut self) {
        if let Some(capture) = self.capture.take() {
            capture.stop();
        }
    }
}
