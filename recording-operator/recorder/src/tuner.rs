//! `recorder tuner`: finds the pitch of what people play, for the screen of a studio.
//!
//! It takes some channels of a Source from PipeWire, and serves `GET /state`. It has the last
//! quarter of a second of the sound in memory, and saves nothing.
//!
//! [`command`] reads the command line, and [`program`] hears the sound while somebody reads
//! the state. For each block, the [`ear`] finds the pitch of the loudest channels with a
//! [`pitch::Detector`], and [`state`] makes the line that the reader gets.

pub mod command;
pub mod ear;
mod partial;
mod period;
pub mod pitch;
pub mod program;
#[cfg(test)]
mod sounds;
pub mod state;
#[cfg(test)]
mod tests;
mod track;
