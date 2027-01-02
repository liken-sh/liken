//! The wait for weston.ini.

use std::os::fd::AsFd;
use std::path::Path;
use std::time::{Duration, Instant};

use rustix::process::Signal;
use supervise::arrivals::Arrivals;
use supervise::daemon::ready;
use supervise::signals::Signals;

/// The longest time between two looks at the file. An event ends a wait sooner, but none can
/// come while the directory of the file doesn't exist.
const FALLBACK: Duration = Duration::from_secs(1);

/// Returns when the file exists, and fails when it doesn't within the limit. It returns the
/// signal that ended the wait, if one did.
pub fn wait(file: &Path, signals: &Signals, limit: Duration) -> Result<Option<Signal>, String> {
    let until = Instant::now() + limit;
    let [terminate, interrupt] = signals.descriptors();
    let mut arrivals = None;
    loop {
        // The watch opens before the look, so that no arrival falls between the two.
        if arrivals.is_none() {
            arrivals = Arrivals::of(file).ok();
        }
        if let Some(signal) = signals.arrived() {
            return Ok(Some(signal));
        }
        if file.exists() {
            return Ok(None);
        }
        let now = Instant::now();
        if now >= until {
            return Err(format!(
                "{} did not appear within {} seconds",
                file.display(),
                limit.as_secs()
            ));
        }
        let mut descriptors = vec![terminate, interrupt];
        descriptors.extend(arrivals.as_ref().map(AsFd::as_fd));
        ready(&descriptors, Some(until.min(now + FALLBACK)));
        if let Some(watch) = &arrivals {
            watch.arrived();
        }
    }
}
