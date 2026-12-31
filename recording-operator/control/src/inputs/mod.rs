//! The inputs of a Studio as a person thinks of them, and what the mixer does with them.

mod mixers;
pub mod mutes;
pub mod named;
mod playback;
mod rows;
mod switch;
mod units;

pub use mixers::{input_rows, mark_split, playback_at};
pub use playback::Playback;
pub use rows::{InputRow, InputTrack, print};
pub use switch::SongSwitch;
pub use units::{Unit, rows_of, units_of_session};
