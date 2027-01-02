//! The programs of the outbox pods and the solver pods. Each serves HTTP to
//! the operator, and asks the plate-solver in its pod over a Unix socket.

pub mod centering;
pub mod layout;
pub mod listing;
pub mod log;
pub mod outbox;
pub mod server;
pub mod solver;
