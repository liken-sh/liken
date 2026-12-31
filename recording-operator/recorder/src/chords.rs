//! The chord finder: which chord sounds now on each input of `spec.chords.inputs`, and which one
//! is next when it can know that.
//!
//! The crate `chord-ear` finds the chords in a sound. `recorder chords` hears the inputs while
//! somebody reads its state, and `recorder name-chords` reads the tracks of a session in the
//! archive.

pub mod command;
mod file;
mod finder;
mod folder;
pub mod job;
mod later;
mod model;
pub mod program;
mod scalar;
pub mod server;
mod sound;
mod splitter;
mod state;
mod stretch;
mod take;
mod track;

#[cfg(test)]
mod tests;

/// Nanoseconds. A time is one on `CLOCK_MONOTONIC`, and a place in a song counts from its start.
type Nanos = i64;

const SECOND: Nanos = 1_000_000_000;
const MILLISECOND: Nanos = 1_000_000;

/// The peak below which nobody plays, -60 dBFS as for the splitter.
const QUIET: f32 = 32.0 / 32768.0;

/// A silence after which another song begins. A break in the middle of a song is mostly shorter.
/// The ear knows nothing about the next song then, and expects no chords of the last one.
const SONG_GAP: Nanos = 4 * SECOND;

/// How many of something there are, such as "1 chord" or "2 chords".
fn count(number: usize, noun: &str) -> String {
    let plural = if number == 1 { "" } else { "s" };
    format!("{number} {noun}{plural}")
}
