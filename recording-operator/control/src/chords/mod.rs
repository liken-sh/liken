//! The chords of the room: the loop that the clock has, and what somebody plays now. Names
//! come from the code that the bass uses for a hand, so both hear the same chord.

mod beside;
mod field;
mod heard;
mod keyboard;
mod line;
mod looped;
#[cfg(test)]
mod real_sounds;
mod saving;
mod teaching;

pub use beside::{Beside, TunersPlace};
pub use field::ChordField;
pub use heard::{HeardChords, PastChord, SongChords, SongForm};
pub use keyboard::{PlayedKey, chord_in, chords_of_keys};
pub use saving::LoopSaving;
pub(crate) use teaching::teaching_foot;
pub use teaching::{LateChords, Listening};

use crate::time::Span;

/// How long a chord has to sound until the page names it, so that the fingers of one chord
/// don't show three.
const SURELY_HELD: Span = Span::millis(80);

/// The limit of `spec.clock.loop.bars` in the CRD.
pub const LONGEST_LOOP: usize = 32;
