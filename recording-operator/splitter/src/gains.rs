//! Takes the parts that are out from the song.
//!
//! What a player hears is the song minus those parts, and not the sum of the
//! others. So with nothing out it's the song itself, whatever the model does.

use std::time::Duration;

/// How long a part takes to go or to come back. A jump would click.
const RAMP: Duration = Duration::from_millis(50);

pub struct Gains {
    /// How much one frame changes a gain.
    slope: f32,
    /// How much of the sound comes through.
    master: Ramp,
    /// How much of each part is taken away.
    taken: Vec<Ramp>,
}

/// A gain on its way to another one.
#[derive(Clone, Copy)]
pub struct Ramp {
    pub now: f32,
    pub to: f32,
}

impl Ramp {
    pub fn advance(&mut self, slope: f32) {
        self.now += (self.to - self.now).clamp(-slope, slope);
    }

    fn is(&self, value: f32) -> bool {
        self.now == value && self.to == value
    }
}

fn slope(rate: u32) -> f32 {
    1.0 / (RAMP.as_secs_f32() * rate as f32)
}

impl Gains {
    /// Nothing comes through until [`open`](Self::open).
    pub fn new(parts: usize, rate: u32) -> Self {
        let closed = Ramp { now: 0.0, to: 0.0 };
        Self {
            slope: slope(rate),
            master: closed,
            taken: vec![closed; parts],
        }
    }

    pub fn change_rate(&mut self, rate: u32) {
        self.slope = slope(rate);
    }

    pub fn open(&mut self) {
        self.master.to = 1.0;
    }

    /// Says which parts are out.
    pub fn take(&mut self, out: &[bool]) {
        for (ramp, out) in self.taken.iter_mut().zip(out) {
            ramp.to = f32::from(u8::from(*out));
            // Nobody hears a ramp yet, and it would let a part through.
            if self.master.now == 0.0 {
                ramp.now = ramp.to;
            }
        }
    }

    /// Appends what a player hears to `heard`. Each frame of `all` has the
    /// left and the right sample of the song, and then those of each part.
    pub fn mix(&mut self, all: &[f32], heard: &mut Vec<f32>) {
        let width = 2 + 2 * self.taken.len();
        let is_whole = self.master.is(1.0) && self.taken.iter().all(|ramp| ramp.is(0.0));
        for frame in all.chunks_exact(width) {
            let mut sum = [frame[0], frame[1]];
            if !is_whole {
                self.master.advance(self.slope);
                for (ramp, part) in self.taken.iter_mut().zip(frame[2..].as_chunks::<2>().0) {
                    ramp.advance(self.slope);
                    // A part that isn't out has no say, whatever is in it.
                    if ramp.now == 0.0 {
                        continue;
                    }
                    sum[0] -= ramp.now * part[0];
                    sum[1] -= ramp.now * part[1];
                }
                sum = sum.map(|sample| sample * self.master.now);
            }
            // This goes to a mixer and its speakers, so a broken part must
            // never become a sound at full scale.
            heard.extend(sum.map(|sample| {
                if sample.is_finite() {
                    sample.clamp(-1.0, 1.0)
                } else {
                    0.0
                }
            }));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const RATE: u32 = 1_000;

    /// One frame of a song with two parts.
    const FRAME: [f32; 6] = [0.9, -0.9, 0.5, -0.5, 0.3, -0.3];

    fn mix(gains: &mut Gains, frames: usize) -> Vec<f32> {
        let mut heard = Vec::new();
        gains.mix(&FRAME.repeat(frames), &mut heard);
        heard.iter().step_by(2).copied().collect()
    }

    fn open(out: &[bool]) -> Gains {
        let mut gains = Gains::new(2, RATE);
        gains.take(out);
        gains.open();
        mix(&mut gains, 60);
        gains
    }

    #[test]
    fn with_nothing_out_the_sound_is_the_song_to_the_last_bit() {
        assert_eq!(mix(&mut open(&[false, false]), 3), [0.9; 3]);
    }

    #[test]
    fn a_part_that_is_out_is_missing() {
        let heard = mix(&mut open(&[true, false]), 1);
        assert!((heard[0] - 0.4).abs() < 1e-6);
    }

    #[test]
    fn a_part_goes_and_comes_back_in_fifty_milliseconds_without_a_jump() {
        let mut gains = open(&[false, false]);
        gains.take(&[true, true]);
        let going = mix(&mut gains, 55);
        gains.take(&[false, false]);
        let coming = mix(&mut gains, 55);
        let largest = [&[0.9][..], &going, &coming]
            .concat()
            .windows(2)
            .map(|pair| (pair[0] - pair[1]).abs())
            .fold(0.0, f32::max);
        assert!(largest < 0.8 / 45.0, "a jump of {largest}");
        assert!((going[54] - 0.1).abs() < 1e-6);
        assert_eq!(coming[54], 0.9);
    }

    #[test]
    fn nothing_comes_through_before_it_is_open_and_no_part_slips_in() {
        let mut gains = Gains::new(2, RATE);
        assert_eq!(mix(&mut gains, 2), [0.0; 2]);
        gains.take(&[true, true]);
        gains.open();
        let heard = mix(&mut gains, 60);
        assert!(heard.iter().all(|sample| *sample <= 0.1 + 1e-6));
        assert!((heard[59] - 0.1).abs() < 1e-6);
    }

    #[test]
    fn a_broken_part_never_reaches_the_player() {
        let broken = [0.5, 0.5, 0.1, 0.1, f32::NAN, f32::INFINITY];
        for (out, want) in [([true, false], [0.4, 0.4]), ([false, true], [0.0, 0.0])] {
            let mut heard = Vec::new();
            open(&out).mix(&broken, &mut heard);
            assert_eq!(heard, want, "with {out:?} out");
        }
    }

    #[test]
    fn a_part_that_is_louder_than_the_song_stays_in_full_scale() {
        let mut heard = Vec::new();
        open(&[true, false]).mix(&[0.5, -0.5, -2.0, 2.0, 0.0, 0.0], &mut heard);
        assert_eq!(heard, [1.0, -1.0]);
    }
}
