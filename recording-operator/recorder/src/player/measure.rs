//! `recorder measure`, which finds how long a sound takes from the return
//! through the mixer and back to an input.
//!
//! It plays bursts at known frames, and compares the clocks as the player does.
//! So everything that this comparison doesn't know is in the round trip: the
//! latency of the card and of the mixer.

use std::io;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use playback::client::{Client, Cycle, Line, Program, Reading, Tap, Trouble, samples};
use playback::graph::Direction;
use playback::pipewire::stream::Stream;
use playback::profiler::Clocks;

use crate::player::compare::{Compare, Pass};
use crate::player::contract::{Anchor, Measured};
use crate::player::deck::Ear;
use crate::player::tape::{Bell, Tape, tape};
use crate::time::monotonic;

const BURSTS: usize = 8;

/// The fewest that must come back, and how far apart they can be, in
/// milliseconds.
const FEWEST: usize = 6;
const MOST_SPREAD: f64 = 1.0;

/// The time before the first burst, in which the two clocks are compared, and
/// from one burst to the next, in seconds.
const FIRST: f64 = 2.0;
const NEXT: f64 = 0.5;

/// The longest round trip that is looked for, and how early a burst can seem
/// to be, in seconds.
const LONGEST: f64 = 0.4;
const EARLIEST: f64 = 0.005;

/// How much of what came back has to be the burst.
const LIKENESS: f64 = 0.5;

/// The whole time that a measurement can take.
const PATIENCE: Duration = Duration::from_secs(30);

/// Where the bursts go out and come back. The channels count from 0.
pub struct Cable {
    pub sink: String,
    pub returns: Vec<u32>,
    pub source: String,
    pub input: u32,
}

/// One cycle of the input. `end` counts the samples up to its last one.
#[derive(Clone, Copy, Debug)]
struct Heard {
    end: u64,
    reading: Reading,
}

/// Takes the input on the data thread.
struct Microphone {
    samples: rtrb::Producer<f32>,
    heard: rtrb::Producer<Heard>,
    channel: usize,
    end: u64,
}

impl Tap for Microphone {
    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        let Some(mut buffer) = stream.dequeue_buffer() else {
            return;
        };
        let (Some(reading), true) = (cycle.reading, cycle.is_linked) else {
            return;
        };
        let datas = &*buffer.datas_mut();
        let heard = datas.get(self.channel).map_or(&[][..], samples);
        if heard.is_empty() || self.samples.slots() < heard.len() {
            return;
        }
        for sample in heard {
            let _ = self.samples.push(*sample);
        }
        self.end += heard.len() as u64;
        let _ = self.heard.push(Heard {
            end: self.end,
            reading,
        });
    }
}

/// Plays the bursts, and finds them in the input.
pub fn run(cable: Cable) -> Result<Measured, String> {
    let failed = |error: io::Error| format!("Starting the measurement failed: {error}");
    let bell = Bell::new().map_err(failed)?;
    let left = cable.returns.first().copied().unwrap_or_default();
    let right = cable.returns.last().copied().unwrap_or_default();
    let (mut tape, reel) = tape(left, right, bell.clone());
    let (producer, mut input) = rtrb::RingBuffer::new(1 << 18);
    let (heard, mut cycles) = rtrb::RingBuffer::new(1 << 12);
    let microphone = Microphone {
        samples: producer,
        heard,
        channel: cable.input as usize,
        end: 0,
    };
    let ear = Ear::default();
    let trouble = Trouble::new("player", "The Source and the Sink are linked");
    let client = Client::start(Program {
        name: "player",
        lines: vec![
            // The two have no group, so each one has the driver of its device.
            Line {
                device: cable.source.clone(),
                direction: Direction::Output,
                used: vec![cable.input],
                stream: "player-measure",
                group: None,
                tap: Box::new(microphone),
            },
            line(cable.sink, cable.returns, reel),
        ],
        offer: None,
        clocks: Some(listen(cable.source, &ear)),
        trouble: trouble.clone(),
    })
    .map_err(failed)?;

    // PipeWire's clocks have the rate of its graph. Only a cycle tells it.
    let mut rate = 48_000;
    client.open(Some(rate));
    let mut compare = Compare::new(rate);
    let mut samples = Vec::new();
    let mut heard = Vec::new();
    let mut start = None;
    let started = monotonic();
    let bursts = loop {
        bell.wait(Duration::from_millis(100));
        if monotonic() - started > PATIENCE.as_nanos() as u64 {
            client.stop();
            return Err(trouble
                .get()
                .unwrap_or_else(|| "The Sink or the Source gave no sound for 30 seconds".into()));
        }
        while let Ok(sample) = input.pop() {
            samples.push(sample);
        }
        while let Ok(cycle) = cycles.pop() {
            heard.push(cycle);
        }
        if let Some(heard) = *ear.lock().unwrap_or_else(PoisonError::into_inner) {
            compare.hear(heard);
        }
        while let Some(played) = tape.next_cycle() {
            let found = played.reading.rate;
            if found != rate && found != 0 {
                rate = found;
                client.open(Some(rate));
                compare = Compare::new(rate);
                start = None;
                heard.clear();
                break;
            }
            if start.is_none() {
                start = Some(tape.taken() + (FIRST * f64::from(rate)) as u64);
            }
            compare.observe(&played);
        }
        let Some(start) = start else { continue };
        let bursts: Vec<u64> = (0..BURSTS)
            .map(|number| start + (number as f64 * NEXT * f64::from(rate)) as u64)
            .collect();
        write(&tape, &bursts, rate);
        let last = bursts[BURSTS - 1] + (2.0 * NEXT * f64::from(rate)) as u64;
        if tape.taken() > last {
            break bursts;
        }
    };
    client.stop();
    let anchors = compare.anchors(&[Pass {
        begin: 0,
        end: None,
        from: 0,
    }]);
    if anchors.is_empty() {
        return Err("PipeWire didn't tell the clock of the Source".into());
    }
    let trips = trips(&bursts, &anchors, &samples, &heard, rate);
    report(trips)
}

/// The stream to the Sink.
pub fn line(sink: String, returns: Vec<u32>, tap: impl Tap) -> Line {
    Line {
        device: sink,
        direction: Direction::Input,
        used: returns,
        stream: "player",
        group: None,
        tap: Box::new(tap),
    }
}

/// Keeps the newest reading of a Source's clock.
pub fn listen(source: String, ear: &Ear) -> Clocks {
    let ear: Ear = Arc::<Mutex<_>>::clone(ear);
    Clocks::new(source, move |heard| {
        *ear.lock().unwrap_or_else(PoisonError::into_inner) = Some(heard);
    })
}

/// Writes the next frames of the tape, with the bursts in them.
fn write(tape: &Tape, bursts: &[u64], rate: u32) {
    let from = tape.filled().max(tape.taken() + 2 * tape.cycle());
    let to = tape.taken() + u64::from(rate) / 4 + 2 * tape.cycle();
    let sound = burst(rate);
    let sample = |frame: u64| {
        let within = bursts
            .iter()
            .filter_map(|burst| sound.get(frame.checked_sub(*burst)? as usize));
        within.sum::<f32>()
    };
    let frames: Vec<[f32; 2]> = (from..to.max(from)).map(|f| [sample(f); 2]).collect();
    tape.write(from, &frames);
}

/// A tone that rises for 10 ms. It looks like itself at one moment only.
fn burst(rate: u32) -> Vec<f32> {
    const LOW: f64 = 300.0;
    const HIGH: f64 = 8_000.0;
    const LENGTH: f64 = 0.01;
    let count = (LENGTH * f64::from(rate)) as usize;
    (0..count)
        .map(|index| {
            let time = index as f64 / f64::from(rate);
            let turns = LOW * time + (HIGH - LOW) * time * time / (2.0 * LENGTH);
            let window = (std::f64::consts::PI * index as f64 / count as f64).sin();
            (0.5 * window * window * (std::f64::consts::TAU * turns).sin()) as f32
        })
        .collect()
}

/// How long each burst that came back took, in milliseconds.
fn trips(
    bursts: &[u64],
    anchors: &[Anchor],
    samples: &[f32],
    heard: &[Heard],
    rate: u32,
) -> Vec<f64> {
    let rate = f64::from(rate);
    let sound = burst(rate as u32);
    bursts
        .iter()
        .filter_map(|burst| {
            let anchor = anchors.iter().rev().find(|a| a.at <= *burst as i64)?;
            let left = anchor.position as f64 + *burst as f64 - anchor.at as f64;
            // The recorder takes the position of a cycle for the end of what
            // it got then.
            let cycle = heard
                .iter()
                .min_by_key(|cycle| cycle.reading.position.abs_diff(left as u64))?;
            let sample = cycle.end as f64 + left - cycle.reading.position as f64;
            let from = (sample - EARLIEST * rate).max(0.0) as usize;
            let to = ((sample + LONGEST * rate) as usize).min(samples.len());
            let found = find(&sound, samples.get(from..to)?)?;
            Some(((from + found) as f64 - sample) / rate * 1_000.0)
        })
        .collect()
}

/// The place where a sound is, if it's there.
fn find(sound: &[f32], samples: &[f32]) -> Option<usize> {
    let energy = |samples: &[f32]| -> f64 {
        let squares = samples.iter().map(|sample| f64::from(*sample).powi(2));
        squares.sum()
    };
    let whole = energy(sound);
    let likeness = |heard: &[f32]| {
        let both = sound.iter().zip(heard);
        let sum: f64 = both.map(|(a, b)| f64::from(*a) * f64::from(*b)).sum();
        // The mixer can turn the phase around.
        sum.abs()
    };
    let (at, sum) = samples
        .windows(sound.len())
        .map(likeness)
        .enumerate()
        .max_by(|(_, a), (_, b)| a.total_cmp(b))?;
    let found = energy(&samples[at..at + sound.len()]);
    // Below this, it is only the noise of an open input.
    (found > whole * 1e-6 && sum / (whole * found).sqrt() > LIKENESS).then_some(at)
}

fn report(mut trips: Vec<f64>) -> Result<Measured, String> {
    trips.sort_by(f64::total_cmp);
    let count = trips.len();
    if count < FEWEST {
        return Err(format!(
            "Only {count} of {BURSTS} bursts came back. Check the cable, and the level of the input"
        ));
    }
    let spread = trips[count - 1] - trips[0];
    if spread > MOST_SPREAD {
        return Err(format!(
            "The bursts came back {spread:.2} ms apart, and it can be at most 1 ms. Try again"
        ));
    }
    Ok(Measured {
        round_trip: format!("{:.2}ms", trips[count / 2]),
        bursts: count as u32,
        spread: format!("{spread:.2}ms"),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    const RATE: u32 = 48_000;

    /// The input of a mixer that gives each burst back after `trip` frames.
    fn heard(bursts: &[u64], trip: u64, level: f32) -> (Vec<f32>, Vec<Heard>) {
        let mut samples: Vec<f32> = (0..200_000u32)
            .map(|index| (index.wrapping_mul(2_654_435_761) as f32 / u32::MAX as f32 - 0.5) * 1e-3)
            .collect();
        for start in bursts {
            let start = (start + trip) as usize;
            for (sample, burst) in samples[start..].iter_mut().zip(burst(RATE)) {
                *sample += burst * level;
            }
        }
        // The clock was at 70,000 when the first sample came.
        let cycles = (1..190).map(|cycle| Heard {
            end: cycle * 1_024,
            reading: Reading {
                position: 70_000 + cycle * 1_024,
                ..Reading::default()
            },
        });
        (samples, cycles.collect())
    }

    /// The frame 0 left the return when the clock was at 70,000.
    fn anchor() -> Anchor {
        Anchor {
            at: 0,
            id: 1,
            cookie: 2,
            position: 70_000,
            doubt: 0.1,
        }
    }

    #[test]
    fn the_time_of_each_burst_is_found_to_the_sample() {
        let bursts: Vec<u64> = (0..8).map(|number| 9_000 + number * 20_000).collect();
        for level in [0.9, -0.02] {
            let (samples, cycles) = heard(&bursts, 288, level);
            let trips = trips(&bursts, &[anchor()], &samples, &cycles, RATE);
            assert_eq!(trips, [6.0; 8]);
            let measured = report(trips).unwrap();
            let want = Measured {
                round_trip: "6.00ms".into(),
                bursts: 8,
                spread: "0.00ms".into(),
            };
            assert_eq!(measured, want);
        }
    }

    #[test]
    fn an_input_without_the_cable_has_no_bursts() {
        let bursts = [9_000, 29_000];
        let (samples, cycles) = heard(&bursts, 288, 0.0);
        let trips = trips(&bursts, &[anchor()], &samples, &cycles, RATE);
        assert!(trips.is_empty(), "{trips:?}");
        assert!(report(trips).unwrap_err().contains("Only 0 of 8"));
        let apart = vec![5.0, 5.0, 5.0, 5.0, 5.0, 6.5];
        assert!(report(apart).unwrap_err().contains("1.50 ms apart"));
    }

    #[test]
    fn the_bursts_go_on_the_tape_at_their_frames() {
        let (tape, mut reel) = tape(0, 0, Bell::new().unwrap());
        reel.play(256, Reading::default());
        write(&tape, &[1_000], RATE);
        let out = reel.play(4_000, Reading::default());
        let first = out.iter().position(|frame| frame[0] != 0.0).unwrap();
        // The first sample of a burst is 0.
        assert_eq!(256 + first, 1_001);
    }
}
