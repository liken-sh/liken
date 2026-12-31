//! When a watch may send its next request.
//!
//! kube's watcher asks again at once, whatever happened. It also takes no notice of an API
//! server that accepts a watch and never answers, and it asks for the same version forever
//! when that version is gone. This module is between the watcher and the API server and
//! decides the wait from how long the last watch ran.

use std::hash::{BuildHasher, RandomState};
use std::time::Duration;
use tokio::time::Instant;

/// A watch that ran this long was a working one, whatever ended it.
const RAN: Duration = Duration::from_secs(1);

const FIRST_WAIT: Duration = Duration::from_secs(1);
/// client-go waits this long after a break, and up to twice as long. An API server that
/// restarts answers again in that time, and nobody has to hear of it.
const BROKEN_WAIT: Duration = Duration::from_millis(800);

const LONGEST_WAIT: Duration = Duration::from_secs(30);

/// The access to a kind, and the kind itself, often come a moment after the pod. So in the
/// first minute a refusal waits at most this long.
const REFUSED_WAIT: Duration = Duration::from_secs(3);
const AT_FIRST: Duration = Duration::from_secs(60);

pub(super) struct Pace {
    began: Instant,
    /// When the API server accepted the last watch, until the next request.
    opened: Option<Instant>,
    failures: u32,
    /// The last request failed, or its answer was useless.
    failed: bool,
    /// The connection of a watch that ran broke.
    broke: bool,
    refused: bool,
    /// The API server has forgotten the version, and the watcher lists again.
    gone: bool,
    /// It did so since the last watch that ran.
    was_gone: bool,
}

impl Pace {
    pub(super) fn new(now: Instant) -> Self {
        Self {
            began: now,
            opened: None,
            failures: 0,
            failed: false,
            broke: false,
            refused: false,
            gone: false,
            was_gone: false,
        }
    }

    pub(super) fn accepted(&mut self, now: Instant) {
        self.opened = Some(now);
    }

    /// The last request failed with this status, or with 0 when it had no answer.
    pub(super) fn failed(&mut self, status: u16) {
        self.failed = true;
        self.refused = matches!(status, 401 | 403 | 404);
        self.gone |= status == 410;
    }

    /// The connection of a watch broke. client-go waits then too, and asks at once only after
    /// a watch that the API server ended.
    pub(super) fn broke(&mut self) {
        (self.failed, self.broke) = (true, true);
    }

    /// The next request goes out at once.
    pub(super) fn reset(&mut self) {
        (self.failed, self.broke, self.gone) = (false, false, false);
    }

    /// Whether the last accepted watch ended before it ran for a second.
    pub(super) fn was_short(&self, now: Instant) -> bool {
        self.opened.is_some_and(|at| now - at < RAN) && !self.gone
    }

    /// Whether the version was too old already since the last watch that ran.
    pub(super) fn was_gone(&self) -> bool {
        self.was_gone
    }

    /// Returns how long the next request has to wait.
    pub(super) fn wait(&mut self, now: Instant) -> Duration {
        self.failed |= self.was_short(now);
        if self.opened.take().is_some_and(|at| now - at >= RAN) {
            (self.failures, self.was_gone) = (0, false);
        }
        if std::mem::take(&mut self.gone) && !std::mem::replace(&mut self.was_gone, true) {
            self.failed = false;
        }
        if !std::mem::take(&mut self.failed) {
            return Duration::ZERO;
        }
        self.failures += 1;
        if std::mem::take(&mut self.broke) && self.failures == 1 {
            return BROKEN_WAIT + BROKEN_WAIT * random() / 1000;
        }
        let longest = if std::mem::take(&mut self.refused) && now - self.began < AT_FIRST {
            REFUSED_WAIT
        } else {
            LONGEST_WAIT
        };
        let doubled = FIRST_WAIT * 2u32.pow(self.failures.min(6) - 1);
        spread(doubled.min(longest))
    }
}

/// Takes up to a quarter off, so that the watches of many pods don't come at the same
/// moment after an outage.
fn spread(wait: Duration) -> Duration {
    wait - wait / 4 * random() / 1000
}

/// Returns a number below 1000.
fn random() -> u32 {
    // std has no other random numbers.
    let part = RandomState::new().hash_one(0u8) % 1000;
    u32::try_from(part).unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn seconds(count: u64) -> Duration {
        Duration::from_secs(count)
    }

    #[test]
    fn the_wait_doubles_up_to_half_a_minute() {
        let now = Instant::now();
        let mut pace = Pace::new(now);
        let waits: Vec<_> = (0..8)
            .map(|_| {
                pace.failed(503);
                pace.wait(now)
            })
            .collect();
        for (wait, longest) in waits.iter().zip([1, 2, 4, 8, 16, 30, 30, 30]) {
            let longest = seconds(longest);
            assert!(*wait <= longest && *wait >= longest / 4 * 3, "{waits:?}");
        }
    }

    #[test]
    fn a_watch_that_ran_ends_the_backoff() {
        let now = Instant::now();
        let mut pace = Pace::new(now);
        for _ in 0..5 {
            pace.failed(0);
            pace.wait(now);
        }
        pace.accepted(now);
        assert_eq!(pace.wait(now + seconds(1)), Duration::ZERO);
        pace.failed(0);
        assert!(pace.wait(now) <= seconds(1));
    }

    #[test]
    fn a_break_waits_as_long_as_in_client_go() {
        let now = Instant::now();
        for _ in 0..100 {
            let mut pace = Pace::new(now);
            pace.accepted(now);
            pace.broke();
            let wait = pace.wait(now + seconds(5)).as_millis();
            assert!((800..1600).contains(&wait), "{wait}");
        }
    }

    #[test]
    fn a_refusal_waits_three_seconds_at_most_in_the_first_minute() {
        let now = Instant::now();
        let mut pace = Pace::new(now);
        let mut wait_at = |after| {
            for _ in 0..6 {
                pace.failed(403);
                pace.wait(now);
            }
            pace.failed(403);
            pace.wait(now + seconds(after))
        };
        assert!(wait_at(59) <= seconds(3));
        assert!(wait_at(60) >= seconds(22));
    }
}
