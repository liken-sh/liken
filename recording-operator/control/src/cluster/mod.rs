//! The Kubernetes API, as the programs of the studio use it.
//!
//! [`Cluster`] sends single requests: each one goes out once, because a key press acts at
//! once or never. [`Watch`] has the objects of a kind as the API server last showed them,
//! and [`watch_one`] follows one object.

mod client;
mod failure;
mod failure_log;
mod pace;
mod pod;
mod watch;
mod watched;

pub use client::Cluster;
pub use failure::Failure;
pub use pod::{InCluster, SERVICE_ACCOUNT};
pub use watch::{Absent, Options, Seen, Selection, Watch, watch_one};
