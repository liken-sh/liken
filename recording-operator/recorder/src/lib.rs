//! The recorder of `recording-operator`.
//!
//! The crate [`hearing`] has the stream that takes the audio from PipeWire. Its
//! [`capture`] hands each block, with PipeWire's clock reading, to a [`ring`]. The
//! [`writer`] takes the blocks from there, asks [`clock`] what is missing
//! between them, and keeps the files of the [`outbox`]. [`archive`] moves
//! the finished files, and [`discard`] deletes them. [`timeline`] finds the
//! frame of each marker.
//!
//! [`beside`] is all that the writer tells anyone else. From there, a thread
//! of its own keeps the [`notes`] of the [`midi`] ports and the [`overview`]
//! of the session. [`listen`] is a command that only serves notes, and
//! [`player`] one that plays the layers of a song. [`conductor`] sends a MIDI
//! clock at the speed of the interface. [`tuner`] finds the pitch of what people play,
//! and [`chords`] the names of the chords. Those two end at a [`bug`].

pub use hearing::{capture, clock, ring};

pub mod align;
pub mod archive;
pub mod backlog;
pub mod beside;
pub mod bug;
pub mod chords;
pub mod clocks;
pub mod conductor;
pub mod copy;
pub mod discard;
mod fault;
pub mod gaps;
pub mod http;
pub mod journal;
pub mod levels;
pub mod listen;
pub mod lock;
pub mod midi;
pub mod notes;
pub mod outbox;
pub mod overview;
pub mod player;
mod power_loss;
#[cfg(test)]
mod realtime;
pub mod record;
pub mod report;
pub mod samples;
pub mod session;
pub mod state;
pub mod summary;
pub mod time;
pub mod timeline;
pub mod tuner;
pub mod volume;
pub mod wav;
pub mod writer;
