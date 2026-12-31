//! The log of a watch that fails. A watch tries again until it works, and an outage can
//! last for hours, so each cause gets one line an hour.

use std::collections::HashMap;
use std::time::Duration;
use tokio::time::Instant;

/// The same cause is logged again after this time.
const AGAIN: Duration = Duration::from_secs(60 * 60);

/// An outage is over when the watch has worked for this long.
pub(super) const STEADY: Duration = Duration::from_secs(60);

/// The most lines in an hour, for causes that differ each time.
const MOST: usize = 10;

#[derive(Default)]
pub(super) struct FailureLog {
    said: HashMap<String, Instant>,
    since: Option<Instant>,
    worked: Option<Instant>,
}

impl FailureLog {
    /// Returns the line for a failure, if it needs one.
    pub(super) fn failed(&mut self, what: &str, cause: &str, now: Instant) -> Option<String> {
        self.worked = None;
        self.since.get_or_insert(now);
        self.said.retain(|_, at| now - *at < AGAIN);
        // Numbers such as a port differ between two failures with the same cause.
        let key = cause.replace(|c: char| c.is_ascii_digit(), "");
        if self.said.contains_key(&key) || self.said.len() >= MOST {
            return None;
        }
        self.said.insert(key, now);
        let last = if self.said.len() == MOST {
            ". More causes are left out for up to an hour"
        } else {
            ""
        };
        Some(format!(
            "The watch of {what} failed, trying again until it succeeds: {cause}{last}"
        ))
    }

    /// The watch works, as far as anybody knows after a moment.
    pub(super) fn worked(&mut self, now: Instant) {
        if self.since.is_some() {
            self.worked = Some(now);
        }
    }

    /// Ends the outage when the watch has worked since `worked`, and returns the line for
    /// it. Nobody needs a line for an outage that had none.
    pub(super) fn is_over(&mut self, what: &str, worked: Instant) -> Option<String> {
        let since = self.since.filter(|_| self.worked == Some(worked))?;
        let told = !self.said.is_empty();
        *self = Self::default();
        let lasted = (worked - since).as_secs();
        told.then(|| format!("The watch of {what} works again, {lasted} s after it failed"))
    }
}
