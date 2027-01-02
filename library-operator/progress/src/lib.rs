//! What the programs of `library-operator` say to each other about the progress of people in films and
//! series: the messages on the bus, their topics, and the rule for what is watched.
//!
//! The operator, which is in Go, reads and writes some of the same messages. The cases in `testdata/` are
//! from its side.

pub mod mark;
pub mod message;
pub mod play;
pub mod position;
pub mod recommendation;
pub mod store;
pub mod topics;
pub mod watched;

pub use mark::Mark;
pub use message::{Message, Unreadable};
pub use play::{Audience, LastStatus, OutsidePlay, Recorded, Report};
pub use recommendation::Press;
pub use store::{StoreReport, Totals};
pub use topics::{PlaybackTopics, Topics};
