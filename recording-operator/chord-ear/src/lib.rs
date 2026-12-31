//! Hears chords in sound and says which one comes next. ear.rs has the arithmetic, and net.rs a
//! small neural net that helps it for a person who hears the sound some seconds later.
//!
//! Nothing here reads a file, asks for the time, or starts a thread, and after [`Ear::new`] nothing
//! allocates. A time is a place in the sound: how much of it came before. The program around it
//! knows when each sample was heard.

mod ear;
pub mod net;

pub use ear::{Beat, Chord, Ear, Heard, MOST_HEARD, SecondNet, State, Third};

/// A place in the sound or a length of it, in nanoseconds. A beat can be before the first sample,
/// so a place can be below 0.
pub type Nanos = i64;

/// A second of sound.
pub const SECOND: Nanos = 1_000_000_000;
