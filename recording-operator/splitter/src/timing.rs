//! How long everything takes, in frames of PipeWire's clock.
//!
//! A step splits one piece of the song. The model hears a window that ends
//! some time after the piece, because the start and the end of what it hears
//! come out worse than the middle.

use std::time::Duration;

/// The length of a step while the machine keeps up.
const HOP: f64 = 3.0;

/// How much of the music after a piece the model hears.
const AHEAD: f64 = 1.0;

/// How long one step fades into the next one.
const FADE: f64 = 0.05;

/// How much of the music before a piece the model hears at least. This
/// limits how much a step can catch up on.
const CONTEXT: f64 = 2.75;

/// How much longer than the last ones a step can take before it's late.
const SPARE: f64 = 0.3;

/// The most of the song that waits to be played. A machine that is too slow
/// for good would otherwise fall behind without an end.
const MOST_BEHIND: f64 = 20.0;

/// How long the song has to be silent before the delay may change. A song
/// can have a rest of a second, and a change there would break its beat.
const PAUSE: f64 = 2.0;

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Timing {
    pub rate: u32,
    /// What the model hears in one step.
    pub window: usize,
    pub hop: usize,
    pub longest_hop: usize,
    pub ahead: usize,
    pub fade: usize,
    pub spare: usize,
    pub most_behind: usize,
    pub pause: usize,
}

/// A piece of the song to split. The positions count frames of the song.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Step {
    pub timing: Timing,
    /// The first frame of the piece.
    pub from: u64,
    /// The length of the piece. The step also computes `fade` frames after
    /// it, over which the next step begins.
    pub hop: usize,
}

impl Timing {
    /// `window` is how many seconds the model hears.
    pub fn new(rate: u32, window: f64) -> Self {
        let frames = |seconds: f64| (seconds * f64::from(rate)).round() as usize;
        Self {
            rate,
            window: (window * f64::from(rate)).ceil() as usize,
            hop: frames(HOP),
            longest_hop: frames((window - FADE - AHEAD - CONTEXT).max(HOP)),
            ahead: frames(AHEAD),
            fade: frames(FADE),
            spare: frames(SPARE),
            most_behind: frames(MOST_BEHIND),
            pause: frames(PAUSE),
        }
    }

    /// The next step, when enough of the song has arrived for one. `split`
    /// is how much is split, and `heard` is how much has arrived.
    ///
    /// A step costs the same for a piece of any length. So after a slow
    /// step, the next one takes everything that has arrived since.
    pub fn next(&self, split: u64, heard: u64) -> Option<Step> {
        let arrived = (heard - split) as usize;
        let hop = arrived.checked_sub(self.fade + self.ahead)?;
        (hop >= self.hop).then(|| Step {
            timing: *self,
            from: split,
            hop: hop.min(self.longest_hop),
        })
    }

    /// How far the player has to stay behind the phone when a step takes
    /// this long. The first frame of a piece waits for the whole piece to
    /// arrive, and then for the step.
    ///
    /// A step longer than the longest piece can't keep up, whatever the delay
    /// is. So one very slow step doesn't make the next songs later than that.
    pub fn delay(&self, step: Duration) -> usize {
        let step = self.frames(step).min(self.longest_hop);
        self.hop.max(step) + self.fade + self.ahead + step + self.spare
    }

    pub fn frames(&self, time: Duration) -> usize {
        (time.as_secs_f64() * f64::from(self.rate)) as usize
    }

    pub fn seconds(&self, frames: u64) -> f64 {
        frames as f64 / f64::from(self.rate)
    }
}

impl Step {
    /// The end of what the model hears.
    pub fn until(&self) -> u64 {
        self.from + (self.hop + self.timing.fade + self.timing.ahead) as u64
    }

    /// How many frames the window has before the piece.
    pub fn context(&self) -> usize {
        self.timing.window - self.hop - self.timing.fade - self.timing.ahead
    }

    /// The frames that the step computes.
    pub fn frames(&self) -> usize {
        self.hop + self.timing.fade
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn timing() -> Timing {
        Timing::new(48_000, 7.8)
    }

    #[test]
    fn the_window_of_the_example_is_a_whole_number_of_frames() {
        assert_eq!(timing().window, 374_400);
    }

    #[test]
    fn a_step_takes_what_has_arrived_up_to_its_longest_length() {
        let seconds = |seconds: f64| (seconds * 48_000.0) as u64;
        for (arrived, want) in [
            (4.0, None),
            (4.05, Some(3.0)),
            (4.65, Some(3.6)),
            (9.0, Some(4.0)),
        ] {
            let step = timing().next(seconds(10.0), seconds(10.0 + arrived));
            assert_eq!(
                step.map(|step| step.hop as u64),
                want.map(seconds),
                "after {arrived} seconds"
            );
        }
    }

    #[test]
    fn the_window_ends_after_the_music_ahead_of_a_piece() {
        let step = timing().next(480_000, 800_000).unwrap();
        assert_eq!(step.until() - step.from, 192_000 + 2_400 + 48_000);
        assert_eq!(step.context() as u64 + step.until() - step.from, 374_400);
    }

    #[test]
    fn a_step_of_two_seconds_gives_a_delay_of_six_and_a_half() {
        let delay =
            |seconds| timing().seconds(timing().delay(Duration::from_secs_f64(seconds)) as u64);
        assert!((delay(2.1) - 6.45).abs() < 0.001);
        // A step longer than the hop makes the next piece longer too.
        assert!((delay(3.5) - 8.35).abs() < 0.001);
    }

    #[test]
    fn a_very_slow_step_counts_no_more_than_the_longest_piece() {
        let delay = |seconds| timing().delay(Duration::from_secs(seconds));
        assert_eq!(delay(18), delay(4));
    }
}
