//! The first page: the keys of the room, the mutes of its inputs, the clock, and the chords. A
//! mute is the mixer's own, so the row shows what the mixer reports, and not what somebody
//! pressed here.

mod digits;
mod help;
mod keys;
mod rows;

pub(crate) use digits::{RowNumbers, digit_cap, digit_caps};
pub(crate) use keys::{CLOCK_KEYS, MAIN_KEYS, is_main_key};
