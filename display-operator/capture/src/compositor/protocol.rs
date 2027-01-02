//! The client half of `weston_capture_v1`, which the compiler writes from weston's own file.
//! weston-output-capture.xml is the one of the release in ../../../weston/VERSION.

#![allow(missing_docs, unused_imports, clippy::all)]

// The generated code names the client crate and the core protocol.
use wayland_client;
use wayland_client::protocol::*;

pub mod __interfaces {
    use wayland_client::protocol::__interfaces::*;
    wayland_scanner::generate_interfaces!("src/compositor/weston-output-capture.xml");
}
use self::__interfaces::*;

wayland_scanner::generate_client_code!("src/compositor/weston-output-capture.xml");
