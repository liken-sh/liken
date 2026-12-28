//! Finds where a frame that went out is on the clock of the inputs.
//!
//! The return and the inputs are two sides of one card, so their clocks run at
//! one speed. But PipeWire counts each from a start of its own, and says only
//! at which time of the machine each count was. One comparison of the two can
//! be off by as much as a thread woke up late. So this takes the median of
//! many.
//!
//! The distance between the two counts stays the same until something breaks,
//! such as a cycle that the card lost. A stretch without a break is a
//! [`Span`], and each one has a distance of its own.

use std::collections::VecDeque;

use playback::client::Reading;
use playback::profiler::Heard;

use crate::player::contract::{Anchor, Cause};
use crate::player::tape::Played;

/// How many cycles the first measurement takes.
const CYCLES: usize = 32;

/// How many cycles a span remembers: more than a minute of them.
const MOST_CYCLES: usize = 4096;

/// How many spans are kept. A run can have an anchor in each.
const MOST_SPANS: usize = 64;

/// How far, in seconds, the distance has to move to be another one, when
/// something says that there was a break.
const MOVED: f64 = 0.000_25;

/// The same when nothing but the times says so.
const DRIFTED: f64 = 0.001;

/// How old the input's clock can be, in nanoseconds. It gives a reading in
/// each of its cycles.
const FRESH: u64 = 500_000_000;

/// The least that a measurement can be off, in milliseconds.
const LEAST_DOUBT: f64 = 0.05;

/// The same for a song at another rate than PipeWire's graph. PipeWire's own
/// converter holds the sound back for 0.6 to 0.65 ms, and doesn't say so.
const CONVERTED_DOUBT: f64 = 0.7;

/// A break that moved the song on the clock of the inputs.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Break {
    /// The first frame after it.
    pub frame: u64,
    pub cause: Cause,
}

#[derive(Debug)]
struct Span {
    first: u64,
    /// Why the one before it ended.
    cause: Option<Cause>,
    /// The clock of the inputs.
    clock: Clock,
    /// The distances that were measured, in frames of the input.
    measured: VecDeque<f64>,
    settled: Option<Settled>,
}

#[derive(Clone, Copy, Debug, PartialEq)]
struct Clock {
    id: u32,
    cookie: u32,
    rate: u32,
}

#[derive(Clone, Copy, Debug)]
struct Settled {
    distance: f64,
    /// In milliseconds.
    doubt: f64,
}

/// A stretch of a run on the tape: the frames from `begin` to `end`, and the
/// place of the first one.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Pass {
    pub begin: u64,
    pub end: Option<u64>,
    pub from: i64,
}

#[derive(Debug)]
pub struct Compare {
    sample_rate: u32,
    source: Option<Heard>,
    last: Option<Played>,
    spans: VecDeque<Span>,
}

impl Compare {
    /// `sample_rate` is the one of the frames that go out.
    pub fn new(sample_rate: u32) -> Self {
        Self {
            sample_rate,
            source: None,
            last: None,
            spans: VecDeque::new(),
        }
    }

    /// Hears the clock of the inputs.
    pub fn hear(&mut self, heard: Heard) {
        self.source = Some(heard);
    }

    /// Adds a cycle of the Sink, and returns the break before it, once it's
    /// known how far that moved the song.
    pub fn observe(&mut self, played: &Played) -> Option<Break> {
        let last = self.last;
        let source = self.source?;
        let (inputs, outputs) = (&source.reading, &played.reading);
        if inputs.rate == 0 || outputs.nanoseconds.abs_diff(inputs.nanoseconds) > FRESH {
            return None;
        }
        self.last = Some(*played);
        let clock = Clock {
            id: inputs.clock_id,
            cookie: source.cookie,
            rate: inputs.rate,
        };
        let distance = self.distance(played, inputs);
        let cause = match (&last, self.spans.back()) {
            (Some(last), Some(span)) if span.clock == clock => break_between(last, played),
            _ => Some(Cause::ClockChanged),
        };
        if last.is_none() || self.spans.is_empty() {
            // Nothing broke before the first cycle, so what is measured from
            // here on holds for a run that began a moment earlier too.
            self.begin(0, clock, None);
        } else if cause.is_some() {
            self.begin(played.frame, clock, cause);
        }
        let span = self.spans.back_mut()?;
        span.measured.push_back(distance);
        if span.measured.len() > MOST_CYCLES {
            span.measured.pop_front();
        }
        if !span.measured.len().is_multiple_of(CYCLES) && span.measured.len() < MOST_CYCLES {
            return None;
        }
        self.settle(played)
    }

    /// The position of the inputs' clock at the moment when frame 0 went out,
    /// if both clocks had always run.
    fn distance(&self, played: &Played, inputs: &Reading) -> f64 {
        let outputs = &played.reading;
        // The new frames go behind what the card has already.
        let waiting = outputs.delay.unsigned_abs() + played.buffered;
        let out = nanoseconds(waiting, outputs.rate);
        // The recorder takes a cycle's position for the end of its audio. What
        // the card had more than that at the time comes later in the files.
        let behind = match inputs.delay.unsigned_abs() {
            0 => 0.0,
            delay => delay as f64 - inputs.duration as f64,
        };
        let later = outputs.nanoseconds as f64 - inputs.nanoseconds as f64 + out;
        let position = inputs.position as f64 + later * f64::from(inputs.rate) / 1e9 + behind;
        position - played.frame as f64 * self.ratio(inputs.rate)
    }

    fn ratio(&self, rate: u32) -> f64 {
        f64::from(rate) / f64::from(self.sample_rate)
    }

    fn begin(&mut self, first: u64, clock: Clock, cause: Option<Cause>) {
        // A span that never settled says nothing.
        self.spans.retain(|span| span.settled.is_some());
        self.spans.push_back(Span {
            first,
            cause,
            clock,
            measured: VecDeque::new(),
            settled: None,
        });
        if self.spans.len() > MOST_SPANS {
            self.spans.pop_front();
        }
    }

    /// Measures the newest span again.
    fn settle(&mut self, played: &Played) -> Option<Break> {
        let span = self.spans.back_mut()?;
        let rate = f64::from(span.clock.rate);
        let count = span.measured.len();
        let newest: Vec<f64> = span.measured.iter().skip(count - CYCLES).copied().collect();
        let (recent, _) = median(newest.iter().copied());
        if let Some(settled) = span.settled
            && (recent - settled.distance).abs() > DRIFTED * rate
        {
            // Something moved without a sign. These cycles belong to the next
            // span.
            span.measured.truncate(count - CYCLES);
            let clock = span.clock;
            let back = u64::from(played.frames) * (CYCLES as u64 - 1);
            self.begin(
                played.frame.saturating_sub(back),
                clock,
                Some(Cause::Underrun),
            );
            self.spans.back_mut()?.measured.extend(newest);
            return self.settle(played);
        }
        let is_first = span.settled.is_none();
        let (distance, spread) = median(span.measured.iter().copied());
        // Cycles that follow one another are late for the same reason, so a
        // few of them count as one.
        let doubt = 3.0 * 1.4826 * spread / (count as f64 / 8.0).sqrt() / rate * 1_000.0;
        span.settled = Some(Settled {
            distance,
            doubt: if span.clock.rate == self.sample_rate {
                doubt.max(LEAST_DOUBT)
            } else {
                doubt + CONVERTED_DOUBT
            },
        });
        let (first, cause, clock) = (span.first, span.cause, span.clock);
        if !is_first || self.spans.len() < 2 {
            return None;
        }
        let before = &self.spans[self.spans.len() - 2];
        let same = before.clock == clock
            && before
                .settled
                .is_some_and(|s| (s.distance - distance).abs() <= MOVED * rate);
        if same {
            // The break moved nothing, so both are one span.
            let measured = self.spans.pop_back()?.measured;
            self.spans.back_mut()?.measured.extend(measured);
            return None;
        }
        Some(Break {
            frame: first,
            cause: cause?,
        })
    }

    /// The anchors of the passes of a run. The first one is at the start of a
    /// pass, and another one at each break in it.
    pub fn anchors(&self, passes: &[Pass]) -> Vec<Anchor> {
        let mut anchors = Vec::new();
        for pass in passes {
            for (index, span) in self.spans.iter().enumerate() {
                let end = self.spans.get(index + 1).map(|next| next.first);
                let is_over = end.is_some_and(|end| end <= pass.begin);
                let is_later = pass.end.is_some_and(|end| span.first >= end);
                let Some(settled) = span.settled.filter(|_| !is_over && !is_later) else {
                    continue;
                };
                let frame = span.first.max(pass.begin);
                let position = settled.distance + frame as f64 * self.ratio(span.clock.rate);
                anchors.push(Anchor {
                    at: pass.from + (frame - pass.begin) as i64,
                    id: span.clock.id,
                    cookie: span.clock.cookie,
                    position: position.round().max(0.0) as u64,
                    doubt: (settled.doubt * 100.0).round() / 100.0,
                });
            }
        }
        anchors
    }
}

fn nanoseconds(frames: u64, rate: u32) -> f64 {
    frames as f64 * 1e9 / f64::from(rate.max(1))
}

/// What happened between two cycles of the Sink, if anything did.
fn break_between(last: &Played, next: &Played) -> Option<Cause> {
    let (before, after) = (&last.reading, &next.reading);
    if last.stream != next.stream
        || (before.clock_id, before.rate, before.duration)
            != (after.clock_id, after.rate, after.duration)
    {
        return Some(Cause::ClockChanged);
    }
    (before.position + before.duration != after.position).then_some(Cause::Underrun)
}

/// The median, and the median of how far the values are from it.
fn median(values: impl Iterator<Item = f64>) -> (f64, f64) {
    let middle = |mut values: Vec<f64>| {
        values.sort_by(f64::total_cmp);
        values.get(values.len() / 2).copied().unwrap_or_default()
    };
    let values: Vec<f64> = values.collect();
    let median = middle(values.clone());
    let spread = middle(values.iter().map(|value| (value - median).abs()).collect());
    (median, spread)
}

#[cfg(test)]
mod tests {
    use super::*;

    const CYCLE: u64 = 1_024;

    /// A card whose inputs were at 500,000 when frame 0 went out, with
    /// threads that wake up late.
    struct Card {
        compare: Compare,
        cycle: u64,
        frame: u64,
        /// Frames of the inputs that passed while nothing went out.
        lost: u64,
        /// The same, and the Sink's clock doesn't show it.
        hidden: u64,
        noise: u64,
        delay: i64,
        breaks: Vec<Break>,
        seed: u64,
    }

    fn card(noise: u64) -> Card {
        Card {
            compare: Compare::new(48_000),
            cycle: 0,
            frame: 0,
            lost: 0,
            hidden: 0,
            noise,
            delay: 0,
            breaks: Vec::new(),
            seed: 1,
        }
    }

    impl Card {
        /// How late a thread is this time, in nanoseconds.
        fn late(&mut self) -> u64 {
            self.seed = self
                .seed
                .wrapping_mul(6_364_136_223_846_793_005)
                .wrapping_add(1);
            (self.seed >> 33) % (self.noise + 1)
        }

        fn run(&mut self, cycles: u64) {
            for _ in 0..cycles {
                let began = |frames: u64| 7_000_000_000 + (frames as f64 * 1e9 / 48_000.0) as u64;
                let position = 500_000 + self.cycle * CYCLE;
                let late = self.late();
                self.compare.hear(Heard {
                    cookie: 9,
                    reading: Reading {
                        clock_id: 52,
                        position,
                        rate: 48_000,
                        nanoseconds: began(self.cycle * CYCLE) + late,
                        duration: CYCLE,
                        delay: 0,
                    },
                });
                let late = self.late();
                // The Sink's cycle begins 100 frames after the Source's.
                let played = Played {
                    frame: self.frame,
                    frames: CYCLE as u32,
                    reading: Reading {
                        clock_id: 60,
                        position: self.frame + self.lost,
                        rate: 48_000,
                        nanoseconds: began(self.frame + self.lost + self.hidden + 100) + late,
                        duration: CYCLE,
                        delay: self.delay,
                    },
                    ..Played::default()
                };
                self.breaks.extend(self.compare.observe(&played));
                self.cycle += 1;
                self.frame += CYCLE;
            }
        }
    }

    const WHOLE: Pass = Pass {
        begin: 10_000,
        end: None,
        from: -120_000,
    };

    #[test]
    fn a_frame_gets_the_position_at_which_it_left_the_return() {
        let mut card = card(0);
        card.run(31);
        assert_eq!(card.compare.anchors(&[WHOLE]), []);
        card.run(1);
        let want = Anchor {
            at: -120_000,
            id: 52,
            cookie: 9,
            position: 510_100,
            doubt: 0.05,
        };
        assert_eq!(card.compare.anchors(&[WHOLE]), [want]);
    }

    #[test]
    fn what_the_card_holds_back_counts() {
        let mut card = card(0);
        card.delay = 480;
        card.run(32);
        assert_eq!(card.compare.anchors(&[WHOLE])[0].position, 510_580);
    }

    #[test]
    fn many_late_cycles_give_a_place_that_is_off_by_less_than_half_a_millisecond() {
        let mut card = card(2_000_000);
        card.run(32);
        let early = card.compare.anchors(&[WHOLE])[0];
        card.run(1_000);
        let anchor = card.compare.anchors(&[WHOLE])[0];
        assert!(anchor.position.abs_diff(510_100) < 24, "{anchor:?}");
        assert!(
            anchor.doubt < early.doubt && anchor.doubt < 0.5,
            "{anchor:?}"
        );
        assert_eq!(card.breaks, []);
    }

    #[test]
    fn after_a_jump_there_is_another_anchor() {
        let mut card = card(0);
        card.run(64);
        let passes = [
            Pass {
                end: Some(20_000),
                ..WHOLE
            },
            Pass {
                begin: 20_000,
                end: None,
                from: 960_000,
            },
        ];
        let anchors = card.compare.anchors(&passes);
        let places: Vec<(i64, u64)> = anchors.iter().map(|a| (a.at, a.position)).collect();
        assert_eq!(places, [(-120_000, 510_100), (960_000, 520_100)]);
    }

    #[test]
    fn cycles_that_the_card_lost_give_another_anchor_from_there_on() {
        let mut card = card(0);
        card.run(64);
        // Two cycles pass and nothing goes out.
        (card.cycle, card.lost) = (card.cycle + 2, card.lost + 2 * CYCLE);
        card.run(31);
        assert_eq!(card.compare.anchors(&[WHOLE]).len(), 1);
        card.run(33);
        let anchors = card.compare.anchors(&[WHOLE]);
        assert_eq!(anchors.len(), 2);
        let first = 64 * CYCLE;
        assert_eq!(anchors[1].at, -120_000 + first as i64 - 10_000);
        assert_eq!(anchors[1].position, 500_100 + first + 2 * CYCLE);
        let cause = Cause::Underrun;
        assert_eq!(
            card.breaks,
            [Break {
                frame: first,
                cause
            }]
        );
        // A run that begins after it has only the new one.
        let later = Pass {
            begin: first + 5_000,
            ..WHOLE
        };
        assert_eq!(card.compare.anchors(&[later]).len(), 1);
    }

    #[test]
    fn a_loss_that_no_clock_shows_is_found_by_the_time() {
        let mut card = card(0);
        card.run(64);
        (card.cycle, card.hidden) = (card.cycle + 1, CYCLE);
        card.run(96);
        assert_eq!(card.breaks.len(), 1);
        assert_eq!(card.compare.anchors(&[WHOLE]).len(), 2);
    }

    #[test]
    fn a_break_that_moves_nothing_changes_nothing() {
        let mut card = card(100_000);
        card.run(64);
        let stream = card.compare.last.as_mut().unwrap();
        stream.stream = 7;
        card.run(64);
        assert_eq!(card.compare.anchors(&[WHOLE]).len(), 1);
        assert_eq!(card.breaks, []);
        assert_eq!(card.compare.spans[0].measured.len(), 128);
    }

    #[test]
    fn an_input_without_a_clock_gives_no_anchor() {
        let mut card = card(0);
        card.run(1);
        let old = card.compare.source;
        card.run(64);
        card.compare = Compare::new(48_000);
        card.compare.source = old;
        let played = Played {
            reading: Reading {
                nanoseconds: 90_000_000_000,
                ..Reading::default()
            },
            ..Played::default()
        };
        assert_eq!(card.compare.observe(&played), None);
        assert!(card.compare.spans.is_empty());
    }
}
