//! Finds the place in the Source's clock at which the Sink plays a frame.
//!
//! The Source and the Sink are two sides of one card, so their clocks run at
//! one speed. But PipeWire counts each from a start of its own. The recorder
//! writes by the Source's clock, and what it saves of the song has to be
//! where the player heard it.

use crate::ring::Reading;

/// How many of the Sink's cycles one measurement takes. The time of a single
/// cycle can be off by some hundred microseconds.
const CYCLES: usize = 32;

/// How far, in seconds, a measurement may be from the place in use. The
/// place stays the same within that, because each change is a small jump in
/// what the recorder saves.
const TOLERANCE: f64 = 0.003;

/// What the Sink played, and when.
#[derive(Clone, Copy, Debug)]
pub struct Played {
    /// The first frame of a cycle.
    pub frame: u64,
    /// `CLOCK_MONOTONIC` at the start of that cycle.
    pub nanoseconds: u64,
}

#[derive(Debug, Default)]
pub struct Align {
    /// What to add to a frame for its position in the Source's clock.
    offset: Option<i64>,
    is_measured: bool,
    measured: Vec<f64>,
}

impl Align {
    /// The position of a frame. Until the first measurement, `guess` is it.
    pub fn position(&mut self, frame: u64, guess: u64) -> u64 {
        let offset = *self.offset.get_or_insert(guess as i64 - frame as i64);
        frame.saturating_add_signed(offset)
    }

    /// The Source's clock changed, so nothing that was measured counts.
    pub fn reset(&mut self) {
        *self = Self::default();
    }

    /// Adds what the Sink played, and a reading of the Source's clock from
    /// about the same time.
    pub fn observe(&mut self, played: Played, source: &Reading) {
        let later = played.nanoseconds as i64 - source.nanoseconds as i64;
        let position = source.position as f64 + later as f64 * f64::from(source.rate) / 1e9;
        self.measured.push(position - played.frame as f64);
        if self.measured.len() < CYCLES {
            return;
        }
        self.measured.sort_by(f64::total_cmp);
        let middle = self.measured[CYCLES / 2];
        self.measured.clear();
        let tolerance = TOLERANCE * f64::from(source.rate);
        let is_off = self
            .offset
            .is_none_or(|offset| (middle - offset as f64).abs() > tolerance);
        if !self.is_measured || is_off {
            self.offset = Some(middle.round() as i64);
            self.is_measured = true;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The Sink plays frame 1000 when the Source's clock is at 500,000, and
    /// each reading is off by up to `noise` nanoseconds.
    fn observe(align: &mut Align, cycles: u64, shift: u64, noise: i64) {
        for cycle in 0..cycles {
            let nanoseconds = 7_000_000_000 + cycle * 20_000_000;
            let source = Reading {
                clock_id: 1,
                position: 500_000 + cycle * 960,
                rate: 48_000,
                nanoseconds,
                ..Reading::default()
            };
            let off = (cycle as i64 % 3 - 1) * noise;
            let played = Played {
                frame: 1_000 + shift + cycle * 960 + 480,
                nanoseconds: (nanoseconds + 10_000_000).saturating_add_signed(off),
            };
            align.observe(played, &source);
        }
    }

    #[test]
    fn a_frame_gets_the_position_at_which_the_sink_plays_it() {
        let mut align = Align::default();
        assert_eq!(align.position(10, 5_000), 5_000);
        assert_eq!(align.position(20, 9_000), 5_010);
        observe(&mut align, 32, 0, 300_000);
        assert_eq!(align.position(1_000, 0), 500_000);
    }

    #[test]
    fn the_position_moves_only_when_the_sink_lost_its_place() {
        let mut align = Align::default();
        observe(&mut align, 32, 0, 0);
        observe(&mut align, 32, 100, 0);
        assert_eq!(align.position(1_000, 0), 500_000);
        observe(&mut align, 32, 4_800, 0);
        assert_eq!(align.position(1_000, 0), 495_200);
        align.reset();
        assert_eq!(align.position(1_000, 7), 7);
    }
}
