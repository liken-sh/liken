//! What runs in a song: somebody listens, or plays a take. The room is recorded all the time,
//! so a take is only two places in the files. Nobody waits for anything when it ends, and no
//! attempt with sound is lost.

mod attempt;
mod choice;
mod ears;
mod kept;
mod lead_in;
mod place;
mod run;
mod tally;
mod who;

pub use ears::Ears;
pub use kept::{HeardRows, KeptTake};
pub use run::{PlayedNote, Run};

pub(crate) use ears::SURELY_PLAYED;
pub(crate) use run::{EARLY_BEAT, LONGEST_LINE, LOST_PATIENCE};
