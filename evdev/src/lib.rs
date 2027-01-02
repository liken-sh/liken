//! The input devices of Linux: keyboards, controllers, and remotes.
//!
//! The kernel gives each input device a character node under `/dev/input`. A program asks a node
//! what it can send, says what of it it wants, and reads records of a fixed size. All of this is a
//! stable ABI. One thing that a person holds can have several nodes, for example one for the
//! buttons of a gamepad and one for its motion sensors.
//!
//! The crate knows no keys. Which nodes a program reads, and what a code means, is up to the
//! program.

mod codes;
mod device;
mod records;

pub use codes::{Codes, Kind};
pub use device::{DIRECTORY, Device, Events, paths};
pub use records::{Record, Records};
