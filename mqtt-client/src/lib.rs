//! How a pod connects to a `Broker` of `mqtt-operator`, and what happens to
//! a message while there is no session.
//!
//! [`open`] gives three things: a [`Client`] that sends, the [`Events`] that
//! arrive, and the [`Connection`] that does the work while it runs. The
//! client sends in one of three ways, and the choice says what an outage of
//! the broker does to the message:
//!
//! - [`Client::event`] is for something that matters only now, such as a key
//!   press. While there is no session it is refused, and it is never sent
//!   later.
//! - [`Client::state`] is for the present value of a topic, such as an
//!   availability. Each session gets the last value again.
//! - [`Client::record`] is for something that must arrive, such as the end
//!   of a film. It waits, and goes out again, until the broker acknowledges
//!   it.
//!
//! The crate knows no topic.

mod address;
mod backoff;
mod client;
mod connection;
mod connection_log;
#[cfg(feature = "fake-broker")]
pub mod fake_broker;
mod log;
mod options;
mod outbox;
mod refused;
mod tls;
mod topic;

pub use address::AddressError;
pub use client::{Client, Receipt};
pub use connection::{Connection, Event, Events, Message, open};
pub use options::{Options, client_id};
pub use refused::{Refused, Undelivered};
pub use tls::{AUTHORITY_FILE, CREDENTIAL_BUNDLE_FILE, Files};
pub use topic::MAX_MESSAGE;
