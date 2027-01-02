//! The client against a broker in this process, over real sockets. Each test
//! waits for a packet or an event, and none waits for time to pass.

mod closing;
mod outage;
mod program;
mod records;
mod retained;
mod sessions;
