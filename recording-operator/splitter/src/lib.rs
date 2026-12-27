//! The splitter of `recording-operator`.
//!
//! [`client`] is the only module that calls PipeWire. Its callbacks move
//! audio through the [`ring`]s and do nothing else. The [`desk`] keeps the
//! [`song`], and decides with [`timing`] what to split next and what to play
//! now. The [`work`] thread takes each step from there to a [`work::Splitter`],
//! which is the [`engine`] outside of the tests. [`state`] is what [`http`]
//! serves.

pub mod align;
pub mod client;
pub mod desk;
pub mod engine;
pub mod feed;
pub mod gains;
pub mod graph;
pub mod http;
pub mod links;
pub mod model;
pub mod resample;
pub mod ring;
pub mod song;
pub mod state;
pub mod time;
pub mod timing;
pub mod work;
