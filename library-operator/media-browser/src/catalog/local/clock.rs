// The indexer waits for quiet and each dropped stream waits to reconnect.
// Both must release the revision lock while they wait so a catalog change
// or a halt can wake them.
use std::sync::MutexGuard;
use std::time::{Duration, Instant};

use super::updates::Shared;

pub(super) trait Clock: Send + 'static {
    fn now(&self) -> Instant;

    fn wait<'a>(
        &mut self,
        shared: &'a Shared,
        revision: MutexGuard<'a, u64>,
        timeout: Option<Duration>,
    ) -> MutexGuard<'a, u64>;
}

#[derive(Clone, Copy)]
pub(super) struct Monotonic;

impl Clock for Monotonic {
    fn now(&self) -> Instant {
        Instant::now()
    }

    fn wait<'a>(
        &mut self,
        shared: &'a Shared,
        revision: MutexGuard<'a, u64>,
        timeout: Option<Duration>,
    ) -> MutexGuard<'a, u64> {
        match timeout {
            None => shared.signal.wait(revision).unwrap(),
            Some(delay) => {
                shared
                    .signal
                    .wait_timeout(revision, delay)
                    .unwrap_or_else(|held| held.into_inner())
                    .0
            }
        }
    }
}

#[cfg(test)]
pub(super) use manual::Manual;

#[cfg(test)]
mod manual {
    use super::*;
    use crate::catalog::Change;

    type Event = (Duration, fn(&Shared));

    // Advance to the event or the deadline, whichever comes first. The
    // indexer's untimed wait still follows the real feed when a test runs
    // it on another thread.
    #[derive(Clone)]
    pub(crate) struct Manual {
        start: Instant,
        elapsed: Duration,
        event: Option<Event>,
    }

    impl Manual {
        pub(crate) fn new() -> Self {
            Self {
                start: Instant::now(),
                elapsed: Duration::ZERO,
                event: None,
            }
        }

        pub(crate) fn changing_after(at: Duration) -> Self {
            Self {
                event: Some((at, |shared| shared.mark(Change::Catalog))),
                ..Self::new()
            }
        }

        pub(crate) fn stopping_after(at: Duration) -> Self {
            Self {
                event: Some((at, Shared::halt)),
                ..Self::new()
            }
        }

        pub(crate) fn elapsed(&self) -> Duration {
            self.elapsed
        }
    }

    fn notified<'a>(shared: &Shared, revision: MutexGuard<'a, u64>) -> MutexGuard<'a, u64> {
        let (revision, timeout) = shared
            .signal
            .wait_timeout(revision, Duration::from_secs(5))
            .unwrap();
        assert!(
            !timeout.timed_out(),
            "catalog event failed to wake the waiter"
        );
        revision
    }

    impl Clock for Manual {
        fn now(&self) -> Instant {
            self.start + self.elapsed
        }

        fn wait<'a>(
            &mut self,
            shared: &'a Shared,
            revision: MutexGuard<'a, u64>,
            timeout: Option<Duration>,
        ) -> MutexGuard<'a, u64> {
            if let Some((at, fire)) = self.event
                && timeout.is_none_or(|delay| self.elapsed + delay >= at)
            {
                self.event = None;
                self.elapsed = at;
                // Both mark and halt take the revision lock before they
                // notify. Keep it until the real wait starts so the test
                // also catches a missing notification.
                std::thread::scope(|scope| {
                    scope.spawn(|| fire(shared));
                    drop(notified(shared, revision));
                });
                return shared.revision.lock().unwrap();
            }
            if let Some(delay) = timeout {
                self.elapsed += delay;
                return revision;
            }
            notified(shared, revision)
        }
    }
}
