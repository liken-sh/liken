//! The recorder of `recording-operator`.
//!
//! [`capture`] is the only module that calls PipeWire. It hands each
//! block of audio, with PipeWire's clock reading, to a [`ring`]. The
//! [`writer`] takes the blocks from there, asks [`clock`] what is missing
//! between them, and keeps the files of the [`outbox`]. [`archive`] moves
//! the finished files, and [`discard`] deletes them. [`timeline`] finds the
//! frame of each marker.

pub mod archive;
pub mod backlog;
pub mod capture;
pub mod clock;
pub mod copy;
pub mod discard;
pub mod gaps;
pub mod graph;
pub mod http;
pub mod levels;
pub mod links;
pub mod lock;
pub mod outbox;
pub mod record;
pub mod report;
pub mod ring;
pub mod samples;
pub mod session;
pub mod state;
pub mod summary;
pub mod timeline;
pub mod volume;
pub mod wav;
pub mod writer;
