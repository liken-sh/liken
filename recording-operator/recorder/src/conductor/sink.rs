//! The Sink's clock: at which time of the machine each frame is.
//!
//! PipeWire says it once in each cycle, at the time at which a thread woke up,
//! which can be a little late. So this follows the readings slowly. Between two
//! of them, and for the start of the next cycle, it counts on. So the length of
//! a cycle doesn't move a tick.

use playback::client::{Cycle, Reading, Tap, fill};
use playback::pipewire::stream::Stream;

use crate::player::tape::Bell;
use crate::ring::written;

/// The cycles that the conductor can be behind before it misses one.
const CYCLES: usize = 1024;

/// How long the clock is measured before the first tick, and in how many
/// cycles at least.
const SETTLING: f64 = 250e6;
const LEAST_CYCLES: u32 = 8;

/// How fast the clock follows the readings, in nanoseconds. A sound card that
/// is 100 millionths off is then 0.05 ms ahead or behind all the time.
const PACE: f64 = 500e6;

/// How far a reading can be from the clock, in nanoseconds, and how many of them
/// in a row before the clock has moved. One thread that wakes up late is no
/// break.
const MOVED: f64 = 2e6;
const STRAYS: u32 = 4;

/// The realtime end: a silent stream that passes on the clock.
pub struct Silence {
    readings: rtrb::Producer<Reading>,
    bell: Bell,
}

pub fn silence(bell: Bell) -> (Silence, rtrb::Consumer<Reading>) {
    let (readings, heard) = written(CYCLES);
    (Silence { readings, bell }, heard)
}

impl Silence {
    fn pass_on(&mut self, reading: Reading) {
        // Without space, the conductor is stuck.
        let _ = self.readings.push(reading);
        self.bell.ring();
    }
}

impl Tap for Silence {
    fn process(&mut self, stream: &Stream, cycle: Cycle) {
        fill(stream, |_, _| {});
        // A stream without a link can have the clock of another device.
        if let Some(reading) = cycle.reading.filter(|_| cycle.is_linked) {
            self.pass_on(reading);
        }
    }
}

/// What a reading says about the clock.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Heard {
    Good,
    /// It is off. A thread woke up late, or it's the first one after a break.
    Stray,
    /// The card lost time that its clock doesn't count.
    Moved,
    /// Another device drives the stream, or the rate is another one.
    Other,
}

/// A clock with at least one reading.
#[derive(Clone, Copy, Debug)]
pub struct Clock {
    id: u32,
    pub rate: u32,
    /// A frame, and its time in nanoseconds.
    frame: u64,
    time: f64,
    began: f64,
    readings: u32,
    strays: u32,
}

impl Clock {
    pub fn new(reading: &Reading) -> Self {
        Self {
            id: reading.clock_id,
            rate: reading.rate,
            frame: reading.position,
            time: reading.nanoseconds as f64,
            began: reading.nanoseconds as f64,
            readings: 1,
            strays: 0,
        }
    }

    pub fn hear(&mut self, reading: &Reading) -> Heard {
        if (reading.clock_id, reading.rate) != (self.id, self.rate) {
            return Heard::Other;
        }
        let expected = self.time(reading.position);
        let late = reading.nanoseconds as f64 - expected;
        if late.abs() > MOVED {
            self.strays += 1;
            return if self.strays < STRAYS {
                Heard::Stray
            } else {
                Heard::Moved
            };
        }
        self.strays = 0;
        self.readings = self.readings.saturating_add(1);
        // The mean of the first readings, and later mostly what it was.
        let share = (1.0 / f64::from(self.readings)).max((expected - self.time) / PACE);
        self.time = expected + late * share.clamp(0.0, 1.0);
        self.frame = reading.position;
        Heard::Good
    }

    pub fn is_settled(&self) -> bool {
        self.readings >= LEAST_CYCLES && self.time - self.began >= SETTLING
    }

    /// `CLOCK_MONOTONIC` at a frame.
    pub fn time(&self, frame: u64) -> f64 {
        let frames = frame.wrapping_sub(self.frame) as i64;
        self.time + frames as f64 * 1e9 / f64::from(self.rate)
    }

    /// The first frame that isn't before a time.
    pub fn frame(&self, time: f64) -> u64 {
        let frames = (time - self.time) * f64::from(self.rate) / 1e9;
        self.frame.saturating_add_signed(frames.ceil() as i64)
    }
}

/// Measures a clock that began anew, or that nobody has measured yet.
pub fn measure(clock: &mut Option<Clock>, reading: &Reading) {
    let is_same = |clock: &mut Clock| matches!(clock.hear(reading), Heard::Good | Heard::Stray);
    if !clock.as_mut().is_some_and(is_same) {
        *clock = Some(Clock::new(reading));
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::realtime::assert_waits_for_no_memory;

    const CYCLE: u64 = 256;

    /// A card that is 80 millionths too fast.
    fn reading(number: u64, late: u64) -> Reading {
        let position = 7_000 + number * CYCLE;
        Reading {
            clock_id: 1,
            position,
            rate: 48_000,
            nanoseconds: exact(position) as u64 + late,
            duration: CYCLE,
            delay: 0,
        }
    }

    fn exact(frame: u64) -> f64 {
        1e15 + frame as f64 * 1e9 / (48_000.0 * 1.000_08)
    }

    #[test]
    fn a_cycle_never_allocates_also_when_nobody_reads() {
        let (mut silence, mut heard) = silence(Bell::new().unwrap());
        let mut cycles = |numbers: std::ops::Range<u64>| {
            numbers.for_each(|number| silence.pass_on(reading(number, 0)));
        };
        cycles(0..1);
        assert_waits_for_no_memory(|| cycles(1..CYCLES as u64 + 9));
        assert_eq!(std::iter::from_fn(|| heard.pop().ok()).count(), CYCLES);
    }

    #[test]
    fn late_readings_hardly_move_the_clock() {
        let mut clock = Clock::new(&reading(0, 0));
        for number in 1..10_000 {
            let late = if number % 97 == 0 {
                1_500_000
            } else {
                number * 7_919 % 100_000
            };
            assert_eq!(clock.hear(&reading(number, late)), Heard::Good);
            let next = 7_000 + (number + 1) * CYCLE;
            let off = clock.time(next) - exact(next);
            assert!(!clock.is_settled() || off.abs() < 200_000.0, "{off}");
        }
        let frame = 7_000 + 10_001 * CYCLE;
        assert_eq!(clock.frame(clock.time(frame) - 1.0), frame);
        assert_eq!(clock.frame(clock.time(frame) + 1_000.0), frame + 1);
    }

    #[test]
    fn a_clock_settles_after_a_quarter_of_a_second() {
        let mut clock = Clock::new(&reading(0, 0));
        let settled = (1..100).find(|number| {
            clock.hear(&reading(*number, 0));
            clock.is_settled()
        });
        assert_eq!(settled, Some(47));
    }

    #[test]
    fn a_lost_stretch_is_a_break_and_one_late_thread_is_none() {
        let mut clock = Clock::new(&reading(0, 0));
        let mut hear = |number, late| clock.hear(&reading(number, late));
        assert!((1..100).all(|number| hear(number, 0) == Heard::Good));
        assert!((100..103).all(|number| hear(number, 9_000_000) == Heard::Stray));
        // A cycle that this program missed, and the time says so too.
        assert!((105..200).all(|number| hear(number, 0) == Heard::Good));
        let lost: Vec<Heard> = (200..204).map(|number| hear(number, 3_000_000)).collect();
        assert_eq!(lost[2..], [Heard::Stray, Heard::Moved]);
    }

    #[test]
    fn a_new_clock_is_measured_from_the_break_on() {
        let mut clock = None;
        let settles = |clock: &mut Option<Clock>, numbers: std::ops::Range<u64>, late: u64| {
            numbers.into_iter().find(|number| {
                // One thread in 20 wakes up late.
                let slept = if number % 20 == 0 { 4_000_000 } else { 0 };
                measure(clock, &reading(*number, late + slept));
                clock.is_some_and(|clock| clock.is_settled())
            })
        };
        assert_eq!(settles(&mut clock, 1..40, 0), None);
        let settled = settles(&mut clock, 41..200, 30_000_000).unwrap();
        assert!((90..96).contains(&settled), "{settled}");
        let off =
            clock.unwrap().time(reading(settled, 0).position) - exact(7_000 + settled * CYCLE);
        assert!((off - 30e6).abs() < 100_000.0, "{off}");
    }

    #[test]
    fn another_device_or_another_rate_is_another_clock() {
        let mut clock = Clock::new(&reading(0, 0));
        for (clock_id, rate) in [(2, 48_000), (1, 44_100)] {
            let other = Reading {
                clock_id,
                rate,
                ..reading(1, 0)
            };
            assert_eq!(clock.hear(&other), Heard::Other);
        }
    }
}
