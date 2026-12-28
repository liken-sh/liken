//! What the splitter's streams do: one captures the Source, one plays on the
//! Sink, and one is a node that a recorder can capture.
//!
//! The crate `playback` keeps them open and linked. This module moves audio
//! between them and the [`ring`](crate::ring)s, and decides nothing about the
//! song.

use playback::client::{Client, Cycle, Line, Offer, Program, Tap, Trouble, fill, samples};
use playback::graph::Direction;
use playback::pipewire::stream::Stream;

use crate::align::Played;
use crate::feed::CUSHION;
use crate::ring::{InletWriter, OutletReader};

/// The node that has the whole song and every part.
pub const NODE: &str = "liken.play-along";

/// How far ahead of the clock a frame of the node can be, in seconds.
const FARTHEST: u64 = 2;

/// Where the song comes from and goes to. The channels count from 0.
#[derive(Clone, Debug)]
pub struct Target {
    pub source: String,
    /// One or two channels.
    pub inputs: Vec<u32>,
    pub sink: String,
    /// One or two channels.
    pub returns: Vec<u32>,
}

/// The realtime ends of the rings.
pub struct Ends {
    pub phone: InletWriter,
    pub sink: OutletReader,
    pub node: OutletReader,
    pub played: rtrb::Producer<Played>,
}

/// The channel of the left side, and the one of the right side. One channel
/// is both.
fn sides(channels: &[u32]) -> (usize, usize) {
    let side = |channel: Option<&u32>| channel.copied().unwrap_or_default() as usize;
    (side(channels.first()), side(channels.last()))
}

/// Starts the client with the splitter's streams.
pub fn start(target: Target, ends: Ends, trouble: Trouble) -> std::io::Result<Client> {
    let (left, right) = sides(&target.inputs);
    let capture = Line {
        device: target.source,
        direction: Direction::Output,
        used: target.inputs,
        stream: "splitter",
        // The Source then drives this stream and the node, whether a recorder
        // is there or not.
        group: Some(NODE),
        tap: Box::new(CaptureTap {
            phone: ends.phone,
            left,
            right,
        }),
    };
    let (left, right) = sides(&target.returns);
    let back = Line {
        device: target.sink,
        direction: Direction::Input,
        used: target.returns,
        stream: "splitter-return",
        group: None,
        tap: Box::new(ReturnTap {
            ring: ends.sink,
            played: ends.played,
            left,
            right,
        }),
    };
    let offer = Offer {
        node: NODE,
        description: "The song and its parts",
        channels: ends.node.channels() as u32,
        tap: Box::new(NodeTap { node: ends.node }),
    };
    let client = Client::start(Program {
        name: "splitter",
        lines: vec![capture, back],
        offer: Some(offer),
        clocks: None,
        trouble,
    })?;
    client.open(None);
    Ok(client)
}

/// Takes the song from the Source, on the data thread.
struct CaptureTap {
    phone: InletWriter,
    left: usize,
    right: usize,
}

impl Tap for CaptureTap {
    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        let Some(mut buffer) = stream.dequeue_buffer() else {
            return;
        };
        while let Some(newer) = stream.dequeue_buffer() {
            buffer = newer;
        }
        let Some(reading) = cycle.reading else {
            return;
        };
        // Without the links, the ports deliver silence. The song has to go
        // on in time, so the silence counts.
        let datas = &*buffer.datas_mut();
        let channel = |index: usize| datas.get(index).map_or(&[][..], samples);
        let (left, right) = (channel(self.left), channel(self.right));
        if !left.is_empty() && left.len() == right.len() {
            self.phone.push(reading, left, right);
        }
    }
}

/// Plays what a player hears on the Sink, on the data thread.
struct ReturnTap {
    ring: OutletReader,
    played: rtrb::Producer<Played>,
    left: usize,
    right: usize,
}

impl Tap for ReturnTap {
    fn begin(&mut self) {
        // What an earlier stream didn't play is old by now.
        self.ring.clear();
    }

    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        let (left, right) = (self.left, self.right);
        fill(stream, |frames, channels| {
            let Some(reading) = cycle.reading else {
                return;
            };
            if !cycle.is_linked || left.max(right) >= channels.len() {
                return;
            }
            let cushion = (CUSHION.as_secs_f32() * reading.rate as f32) as usize;
            // The ring must not be empty before the feeder's next block.
            let cushion = cushion.max(3 * frames);
            let first = self.ring.pull_next(frames, cushion, |done, part| {
                for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                    if left == right {
                        channels[left][done + index] = (frame[0] + frame[1]) * 0.5;
                    } else {
                        channels[left][done + index] = frame[0];
                        channels[right][done + index] = frame[1];
                    }
                }
            });
            if let Some(frame) = first {
                // Without space, the feeder is stuck, and this one is old by
                // the time that it reads it.
                let _ = self.played.push(Played {
                    frame,
                    nanoseconds: reading.nanoseconds,
                });
            }
        });
    }
}

/// Gives a recorder the song and its parts, on the data thread.
struct NodeTap {
    node: OutletReader,
}

impl Tap for NodeTap {
    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        fill(stream, |frames, channels| {
            let Some(reading) = cycle.reading else {
                return;
            };
            let farthest = FARTHEST * u64::from(reading.rate);
            let count = self.node.channels();
            self.node
                .pull_at(reading.position, frames, farthest, |done, part| {
                    for (index, frame) in part.chunks_exact(count).enumerate() {
                        for (channel, sample) in channels.iter_mut().zip(frame) {
                            channel[done + index] = *sample;
                        }
                    }
                });
        });
    }
}
