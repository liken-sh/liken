//! The programs of a studio that talk to the Kubernetes API.
//!
//! `follow-clock` tells the conductor of a `MidiClock` what its Recorder says. `control` reads
//! the keyboard of a studio and decides what its screen shows. Its pages and the picture of the
//! room are pure: the facts and the time come in, and a line and effects go out. The feeds, the
//! keyboard, and the cluster bring what the facts come from.

pub mod chords;
pub mod clock;
pub mod cluster;
pub mod control;
mod decoding;
pub mod effects;
pub mod encoding;
pub mod facts;
#[cfg(feature = "fake-api")]
pub mod fake_api;
pub mod feeds;
pub mod follow_clock;
pub mod inputs;
pub mod keyboard;
pub mod keys;
mod live_view;
pub mod now;
pub mod numbers;
pub mod pages;
pub mod panics;
pub mod player;
pub mod reasons;
pub mod recorder;
#[cfg(test)]
mod replay;
pub mod requests;
pub mod room;
pub mod session;
pub mod song;
pub mod songs;
pub mod state_lines;
pub mod studio;
pub mod take;
pub mod time;
