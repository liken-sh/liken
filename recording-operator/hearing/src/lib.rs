//! Hears a Source.
//!
//! [`listener`] is for a program that works with the sound while it plays. It gives
//! chosen channels in [`blocks`] of one length, with the time of each, and says what is
//! missing. The recorder uses the parts below that: [`capture`] keeps one stream linked
//! to the node, and hands each cycle to a [`ring`] with a reading of PipeWire's
//! [`clock`], which shows what is missing between two cycles.
//!
//! The thread that PipeWire calls only copies. A reader that is late or stops loses its
//! own sound, and nobody else's.

pub mod blocks;
pub mod capture;
pub mod clock;
pub mod listener;
#[cfg(test)]
mod realtime;
pub mod ring;
