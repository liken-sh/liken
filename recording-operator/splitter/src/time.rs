//! The clock of the times in `GET /state`, which the recorder uses too.

use rustix::time::{ClockId, clock_gettime};

/// `CLOCK_MONOTONIC`, in nanoseconds.
pub fn monotonic() -> u64 {
    let now = clock_gettime(ClockId::Monotonic);
    // The monotonic clock is never negative.
    now.tv_sec as u64 * 1_000_000_000 + now.tv_nsec as u64
}

/// The form in which the streams send a time: `CLOCK_MONOTONIC`, in
/// milliseconds.
pub fn milliseconds(nanoseconds: u64) -> u64 {
    nanoseconds / 1_000_000
}
