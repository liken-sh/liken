//! The pitch of one channel over time. A single window of sound can mislead the detector, so
//! a new note has to be there twice. Within a note, a small change is smoothed and a larger
//! one isn't, because the player wants to see the vibrato.

use super::ear::BLOCKS_PER_SECOND;

/// How many cents a pitch is away at most from the start of a note that somebody holds, and
/// from a doubted pitch that it confirms.
const ONE_NOTE: f64 = 100.0;

/// How many cents a pitch can move from one block to the next without a doubt. A vibrato of a
/// half step up and down at 7 Hz moves by 180. A mistake of the detector is an octave or a
/// fifth.
const ONE_STEP: f64 = 200.0;

/// The change in cents below which a pitch is smoothed.
const SMOOTH_BELOW: f64 = 4.0;

/// How much of a very small change counts.
const SMOOTHEST: f64 = 0.4;

/// How many blocks without a pitch are only a breath in the tone.
const PITCH_HOLD: u32 = 2;

/// How long somebody holds a note who plays, half a second. A voice glides away sooner.
const HELD_BLOCKS: u32 = BLOCKS_PER_SECOND / 2;

#[derive(Debug, Default)]
pub struct Track {
    hertz: Option<f64>,
    /// A pitch that is far from `hertz` and came once.
    doubted: Option<f64>,
    missed: u32,
    /// The pitch at the start of the held note.
    began: Option<f64>,
    /// The blocks since then.
    held: u32,
}

impl Track {
    /// Takes the pitch of the next block.
    pub fn hear(&mut self, heard: Option<f64>) {
        match (heard, self.hertz, self.doubted) {
            (Some(hertz), Some(last), _) if apart(hertz, last) <= ONE_STEP => {
                let share = (apart(hertz, last) / SMOOTH_BELOW).clamp(SMOOTHEST, 1.0);
                self.hertz = Some(last * (hertz / last).powf(share));
                (self.doubted, self.missed) = (None, 0);
            }
            (Some(hertz), _, Some(doubted)) if apart(hertz, doubted) <= ONE_NOTE => {
                *self = Self {
                    hertz: Some(hertz),
                    ..Self::default()
                };
            }
            _ => {
                self.doubted = heard;
                self.missed += 1;
                if self.missed > PITCH_HOLD {
                    self.hertz = None;
                }
            }
        }
        let goes_on = self
            .hertz
            .zip(self.began)
            .is_some_and(|(hertz, began)| apart(hertz, began) <= ONE_NOTE);
        if !goes_on {
            (self.began, self.held) = (self.hertz, 0);
        }
        self.held += 1;
    }

    pub fn hertz(&self) -> Option<f64> {
        self.hertz
    }

    /// Whether somebody holds one note.
    pub fn holds(&self) -> bool {
        self.hertz.is_some() && self.held > HELD_BLOCKS
    }
}

/// The distance of two pitches in cents.
pub(super) fn apart(one: f64, other: f64) -> f64 {
    (1200.0 * (one / other).log2()).abs()
}
