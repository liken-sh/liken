//! What the reporter does next, and when.
//!
//! A report counts every gap of a library, which takes a second of a CPU in a large one, and a walk
//! writes the same file in the meantime. So the reporter rests after it has reported.

use std::time::Duration;

/// The rest is at least this long, and at least four times as long as the reports took. So the
/// reports take a fifth of one CPU at most, and a large library is reported less often.
const REST: Duration = Duration::from_secs(5);
const SHARE: u32 = 4;

/// The rows are counted this long after a change, so a walk that writes for an hour costs six counts
/// in a minute. After a count that said nothing, the next one comes as late.
const COUNT: Duration = Duration::from_secs(10);

/// What there is to do.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Turn {
    /// Report the libraries with a run that started or ended. The operator starts the next Job when
    /// it reads that a run ended, so this doesn't wait for the rest.
    Runs,
    /// Report every library, because something in the catalog changed.
    Everything,
    /// Count the rows of every table.
    Count,
    /// Wait for a change, and no longer than this.
    Wait(Option<Duration>),
}

/// The times of what comes next, on the running clock.
#[derive(Debug, Default)]
pub struct Turns {
    rested: Duration,
    count: Option<Duration>,
}

impl Turns {
    /// Chooses from what changed since the last turn.
    pub fn next(&self, now: Duration, runs_changed: bool, rows_changed: bool) -> Turn {
        if runs_changed {
            return Turn::Runs;
        }
        if rows_changed && now >= self.rested {
            return Turn::Everything;
        }
        if self.count.is_some_and(|count| now >= count) {
            return Turn::Count;
        }
        let rested = rows_changed.then_some(self.rested);
        let next = [rested, self.count].into_iter().flatten().min();
        Turn::Wait(next.map(|next| next - now))
    }

    /// Reports were made, and took so long.
    pub fn reported(&mut self, now: Duration, took: Duration) {
        self.rested = now + REST.max(took * SHARE);
    }

    /// The rows need a count, if none is due already.
    pub fn count_later(&mut self, now: Duration) {
        self.count.get_or_insert(now + COUNT);
    }

    /// The rows were counted.
    pub fn counted(&mut self) {
        self.count = None;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn seconds(seconds: u64) -> Duration {
        Duration::from_secs(seconds)
    }

    #[test]
    fn a_change_of_the_rows_waits_for_the_rest_and_a_run_does_not() {
        let mut turns = Turns::default();
        assert_eq!(turns.next(seconds(0), false, true), Turn::Everything);

        turns.reported(seconds(1), seconds(1));

        for (now, runs, rows, expected) in [
            (1, false, false, Turn::Wait(None)),
            (1, false, true, Turn::Wait(Some(seconds(5)))),
            (1, true, true, Turn::Runs),
            (5, false, true, Turn::Wait(Some(seconds(1)))),
            (6, false, true, Turn::Everything),
        ] {
            assert_eq!(turns.next(seconds(now), runs, rows), expected, "{now}");
        }
    }

    #[test]
    fn a_rest_is_longer_after_long_reports() {
        for (took, rest) in [(0, 5), (1, 5), (2, 8), (30, 120)] {
            let mut turns = Turns::default();
            turns.reported(seconds(100), seconds(took));
            let next = turns.next(seconds(100), false, true);
            assert_eq!(next, Turn::Wait(Some(seconds(rest))), "{took}");
        }
    }

    #[test]
    fn the_rows_are_counted_once_for_all_changes_of_ten_seconds() {
        let mut turns = Turns::default();
        turns.count_later(seconds(0));
        turns.count_later(seconds(6));

        let waits = turns.next(seconds(7), false, false);
        assert_eq!(waits, Turn::Wait(Some(seconds(3))));
        assert_eq!(turns.next(seconds(10), false, false), Turn::Count);

        turns.counted();
        assert_eq!(turns.next(seconds(10), false, false), Turn::Wait(None));
    }
}
