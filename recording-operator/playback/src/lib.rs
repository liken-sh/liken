//! Plays on the channels of a mixer, and hears them.
//!
//! The splitter and the player of [`recorder`](../recorder/README.md) are
//! built on this. [`client`] keeps streams linked to devices, by what
//! [`graph`] knows and [`links`] decides. [`profiler`] gives the clock of a
//! device without a link to it. [`resample`] converts a sample rate.

pub mod client;
pub mod graph;
pub mod links;
pub mod profiler;
pub mod resample;

pub use pipewire;
