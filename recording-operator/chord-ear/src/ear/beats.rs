//! The beats of a clock, and what they say about where chords change.

use super::spectrum::{EAR_RATE, HOP};
use crate::{Nanos, SECOND};

/// A chord that changes on a beat is clear in the sound this many frames later. A strum takes time,
/// and the windows have to fill.
pub(super) const CLEAR_AFTER: i64 = 2;

/// The chance that a chord changes in a frame when no clock runs: once in 3 s.
const FREE_CHANGE: f64 = 0.03;

// The same for a clock, on the first beat of a bar, in the middle of one, and on the other beats.
// Most music changes there, in this order. BETWEEN_BEATS leaves room for a chord that somebody plays
// early.
const ON_BAR: f64 = 0.6;
const ON_MIDDLE: f64 = 0.25;
const ON_OTHER: f64 = 0.03;
const BETWEEN_BEATS: f64 = 0.002;

/// How many beats are remembered.
const KEPT: usize = 64;

/// How long a frame is.
pub(super) const FRAME_TIME: Nanos = SECOND * HOP as i64 / EAR_RATE as i64;

/// A beat of a clock.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Beat {
    pub at: Nanos,
    /// Which beat of the bar it is, from 0.
    pub place: u32,
    /// How many beats the bar has.
    pub meter: u32,
}

/// The last beats and the next ones.
pub(super) struct Beats {
    ring: [Beat; KEPT],
    count: usize,
}

impl Beats {
    pub fn new() -> Self {
        Self {
            ring: [Beat::default(); KEPT],
            count: 0,
        }
    }

    pub fn reset(&mut self) {
        self.count = 0;
    }

    pub fn is_empty(&self) -> bool {
        self.count == 0
    }

    pub fn add(&mut self, beat: Beat) {
        if self.count > 0 && beat.at <= self.at(self.count - 1).at {
            return;
        }
        self.ring[self.count % KEPT] = beat;
        self.count += 1;
    }

    fn at(&self, i: usize) -> &Beat {
        &self.ring[i % KEPT]
    }

    /// The chance that a new chord is heard first in this frame.
    pub fn change(&self, frame: i64) -> f64 {
        if self.count == 0 {
            return FREE_CHANGE;
        }
        for i in (self.count.saturating_sub(KEPT)..self.count).rev() {
            let beat = self.at(i);
            let at = frame_of(beat.at) + CLEAR_AFTER;
            if at > frame {
                continue;
            }
            return if at < frame {
                // The clock may be silent for 3 s.
                if i == self.count - 1 && frame - at > 30 {
                    FREE_CHANGE
                } else {
                    BETWEEN_BEATS
                }
            } else if beat.place == 0 {
                ON_BAR
            } else if beat.meter.is_multiple_of(2) && beat.place == beat.meter / 2 {
                ON_MIDDLE
            } else {
                ON_OTHER
            };
        }
        BETWEEN_BEATS
    }

    /// How long a beat is, from the last two.
    pub fn length(&self) -> Nanos {
        if self.count < 2 {
            0
        } else {
            self.at(self.count - 1).at - self.at(self.count - 2).at
        }
    }

    /// The beat closest to a time, also beyond those that are known.
    pub fn nearest(&self, to: Nanos) -> Nanos {
        let length = self.length();
        if length <= 0 {
            return to;
        }
        let last = self.at(self.count - 1).at;
        let half = if to < last { -length / 2 } else { length / 2 };
        last + (to - last + half) / length * length
    }
}

/// The frame that ends nearest to a time.
pub(super) fn frame_of(at: Nanos) -> i64 {
    (at + FRAME_TIME / 2) / FRAME_TIME - 1
}
