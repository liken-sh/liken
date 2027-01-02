//! The programs of the pods and the Jobs that library-operator creates. Each is a mode of one
//! binary, and has no credential of the Kubernetes API.

pub mod allocator;
pub mod catalog;
mod cleanup;
mod close;
pub mod dialogue;
pub mod facts;
pub mod http;
pub mod jellyfin;
pub mod json;
pub mod language;
pub mod letters;
pub mod marks;
pub mod modes;
pub mod notes;
pub mod phases;
pub mod probe;
pub mod progress;
pub mod providers;
#[cfg(test)]
mod recorded;
pub mod report;
pub mod scan;
mod stop;
pub mod subtitles;
pub mod themes;
pub mod titles_place;
pub mod walk;

pub use container::{clock, ending, environment, log, opaque};

use clock::Clock;
use ending::Ending;
use environment::Environment;
use log::Log;

/// What main gives the mode that it runs, and a test makes for itself.
pub struct Program {
    pub environment: Environment,
    pub log: Log,
    pub ending: Ending,
    pub clock: Clock,
}
