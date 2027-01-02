//! The order of the positions in a film that several programs write.
//!
//! Each new observation of a position gets a [`Version`] from the [`Clock`] of the program that made it.
//! A retry or a final status keeps the version of its observation, also when it arrives minutes later. So
//! the newest observation wins, in whatever order the messages come.

mod clock;
mod version;

pub use clock::Clock;
pub use version::{Version, now};
