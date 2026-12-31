//! The clocks of the machine.

use std::sync::Arc;
use std::time::{Duration, SystemTime};

use tokio::time::Instant;

use crate::time::{Span, Time};

/// Says what time it is, on the wall and on the clock that nobody sets. Only the moments of
/// one `Clock` and of its clones can be compared.
#[derive(Clone)]
pub struct Clock {
    wall: Arc<dyn Fn() -> Time + Send + Sync>,
    zero: Instant,
    began: Time,
}

impl Clock {
    /// Reads the clock of the wall with a function, each time that somebody asks.
    #[must_use]
    pub fn new(wall: impl Fn() -> Time + Send + Sync + 'static) -> Self {
        Self {
            began: wall().with_steady(Span::ZERO),
            wall: Arc::new(wall),
            zero: Instant::now(),
        }
    }

    /// A clock of the wall that goes on from a moment, which is now, and that nobody sets.
    #[must_use]
    pub fn at(began: Time) -> Self {
        let zero = Instant::now();
        Self::new(move || began + span(zero.elapsed()))
    }

    #[must_use]
    pub fn of_the_wall() -> Self {
        Self::new(|| Time::from(jiff::Timestamp::try_from(SystemTime::now()).unwrap_or_default()))
    }

    /// Returns when the program began.
    #[must_use]
    pub const fn began(&self) -> Time {
        self.began
    }

    #[must_use]
    pub fn now(&self) -> Time {
        (self.wall)().with_steady(span(self.zero.elapsed()))
    }

    /// Returns the time until a moment, and nothing for one that is over.
    #[must_use]
    pub fn left(&self, at: Time) -> Duration {
        let left = (at - self.now()).as_nanoseconds().max(0);
        Duration::from_nanos(left.unsigned_abs())
    }

    /// Returns when a moment comes, for a timer.
    #[must_use]
    pub fn until(&self, at: Time) -> Instant {
        Instant::now() + self.left(at)
    }
}

fn span(time: Duration) -> Span {
    Span::nanoseconds(i64::try_from(time.as_nanos()).unwrap_or(i64::MAX))
}

#[cfg(test)]
mod tests {
    use std::sync::atomic::{AtomicI64, Ordering};

    use tokio::time::sleep;

    use super::*;

    const EVENING: i64 = 1_798_491_660_000_000_000;

    /// A machine can boot with a wrong time that NTP corrects while the program runs.
    #[tokio::test(start_paused = true)]
    async fn a_clock_of_the_wall_that_jumps_by_an_hour() {
        let wall = Arc::new(AtomicI64::new(EVENING));
        let read = Arc::clone(&wall);
        let clock = Clock::new(move || Time::from_nanoseconds(read.load(Ordering::Relaxed)));
        let before = clock.now();
        let deadline = before + Span::seconds(5);
        for hour in [1, -1] {
            wall.store(EVENING + hour * 3_600_000_000_000, Ordering::Relaxed);
            sleep(Duration::from_secs(2)).await;
            let now = clock.now();
            // The API server has the time of the wall.
            assert_eq!(
                now - Time::from_nanoseconds(EVENING),
                Span::minutes(60 * hour)
            );
        }
        assert_eq!(clock.now() - before, Span::seconds(4));
        assert_eq!(clock.left(deadline), Duration::from_secs(1));
        assert_eq!(clock.clone().now() - clock.began(), Span::seconds(4));
    }
}
