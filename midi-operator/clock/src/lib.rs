//! Plays a part on a MIDI clock. It reads the clock, knows the bar and the tick,
//! and sends the notes. What to play is up to the part, such as the drums or the
//! bass.

#[cfg(any(test, feature = "room"))]
pub mod allocations;
mod cable;
mod devices;
mod follower;
pub mod log;
mod loops;
mod notes;
#[cfg(any(test, feature = "room"))]
pub mod pipes;
#[cfg(any(test, feature = "room"))]
pub mod random;
mod reader;
#[cfg(any(test, feature = "room"))]
pub mod room;
pub mod sender;

pub use cable::{Cable, Ending, Event, FAREWELL, Inputs, Output, error_text};
pub use devices::{Devices, channel, open_input, open_output};
pub use follower::{Follower, Part, Song};
pub use loops::{LoopBar, LoopChord};
pub use notes::Notes;
pub use reader::{BAR_UNKNOWN, Message, NOT_RUNNING, Reader};

/// The rate of a MIDI clock.
pub const TICKS_PER_QUARTER_NOTE: i64 = 24;

/// A moment or the time between two, in nanoseconds. Moments count from the start
/// of the program.
pub type Time = i64;
pub const MILLISECOND: Time = 1_000_000;
