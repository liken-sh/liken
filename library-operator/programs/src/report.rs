//! The reporter, which says on the bus what the catalog of a namespace has. The operator reads the
//! reports, because it has no copy of a catalog itself: a Library's whole status comes from them, and
//! so does its choice of the next Job.
//!
//! It reports a library when a run of it starts or ends, when any table changes, and when the
//! operator publishes new refresh times. It runs until Kubernetes stops it.

mod bus;
mod message;
mod news;
mod read;
mod reporter;
mod turns;

#[cfg(test)]
mod tests;

use crate::modes::Mode;

pub const MODE: Mode = Mode {
    name: "report",
    does: "Publishes a report of each Library on the bus.",
    run: bus::run,
};
