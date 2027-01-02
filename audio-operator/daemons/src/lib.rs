//! The first processes of the containers that run PipeWire and WirePlumber.
//!
//! PipeWire applies a channel layout only when it starts, and WirePlumber exits when its
//! PipeWire goes away. A receiver that is turned off and on again is enough to cause both. So
//! each container's first process starts its daemon again in place, and the crate `supervise`
//! says why the kubelet must not do it.

pub mod bluez;
pub mod bus;
pub mod endpoints;
pub mod pipewire;
pub mod registration;
pub mod socket;
pub mod watch;
pub mod wireplumber;
