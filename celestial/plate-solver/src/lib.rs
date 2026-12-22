//! Finds the stars of a frame, and where a list of stars points.
//!
//! `stars` and `solve` have a question each. `server` serves them over
//! HTTP, and `worker` answers each one in a process of its own.

pub mod catalog;
pub mod center;
pub mod cones;
pub mod detections;
pub mod failure;
pub mod fits;
pub mod frames;
pub mod outline;
pub mod pixels;
pub mod rounding;
pub mod saturation;
pub mod server;
pub mod socket;
pub mod solution;
pub mod solve;
pub mod stars;
pub mod width;
pub mod worker;
