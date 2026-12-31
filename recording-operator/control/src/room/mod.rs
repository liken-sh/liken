//! What the screen shows of the room: the state of the studio and its session, the levels, the
//! notes, the pitches, and the song that somebody plays along to. The page that is open is in
//! `pages`.
//!
//! Nothing here reads a clock or a network. What came of them goes in with its time, and the
//! line of the screen comes out.

pub mod dark;
pub mod hearing;
pub mod levels;
pub mod live;
pub mod live_view;
pub mod loudness;
pub mod notebook;
pub mod pads;
pub mod picture;
pub mod played_parts;
pub mod press;
pub mod remote_clock;
pub mod sequencer_notes;
pub mod sight;
pub mod song;
pub mod song_room;
pub mod steady;
pub mod trouble;
pub mod tuner;

#[cfg(test)]
mod tests;
