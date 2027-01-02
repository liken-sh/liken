//! The parts of a container's first process that runs a daemon as a child.
//!
//! Some daemons have to start again for a reason that is no fault, such as a new mode of a
//! screen or a new channel layout. If such a restart ended the container, the kubelet's crash
//! backoff would apply, whatever the exit status was: 10 seconds at the second restart within ten
//! minutes, 20 at the third, and up to 5 minutes later.
//!
//! So the container's first process runs the daemon as a child and starts it again in place
//! after a planned restart. Every other exit ends the container with the daemon's status, so
//! the kubelet's backoff still limits a crash loop, and the restart count of the container is the
//! number of its crashes.
//!
//! Such a program has one thread. It waits with one poll for the end of its child, for a signal
//! to itself, and for what makes a restart necessary.

pub mod arrivals;
pub mod daemon;
#[cfg(feature = "scene")]
pub mod scene;
pub mod signals;

/// Writes a line to standard output. A reader of the container's log that is gone must not end
/// the daemon, so an error of the write changes nothing, where `println!` would panic.
#[macro_export]
macro_rules! say {
    ($($part:tt)*) => {{
        use std::io::Write as _;
        let _ = writeln!(std::io::stdout(), $($part)*);
    }};
}

/// Writes a line to standard error, and ignores an error as `say!` does.
#[macro_export]
macro_rules! warn {
    ($($part:tt)*) => {{
        use std::io::Write as _;
        let _ = writeln!(std::io::stderr(), $($part)*);
    }};
}
