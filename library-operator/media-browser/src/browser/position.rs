// A press on the screen follows what the player and the store have
// already shown it, even if this machine's wall clock runs behind.
//
// The clock is in memory only, so playback never depends on a disk
// write. After a restart, the wall clock and the positions the screen
// reads from the store put the next press after the earlier ones. The
// order can be wrong only if the wall clock is still behind the last
// press and the store does not have that press yet.
use std::io;

use progress_clock::Version;

#[derive(Default)]
pub(super) struct Clock(progress_clock::Clock);

impl Clock {
    pub(super) fn observe(&mut self, value: &str) -> io::Result<()> {
        let version = Version::accept(value, progress_clock::now())
            .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidData, "invalid progress clock"))?;
        self.0.observe(version);
        Ok(())
    }

    // The version of a press at `now`, after `seen` too. It gives none, and
    // stays as it was, when what it has seen is too far ahead of `now`.
    pub(super) fn issue(&mut self, now: u64, seen: Version) -> io::Result<String> {
        let mut clock = self.0.clone();
        clock.observe(seen);
        let version = clock.next(now)?;
        if !version.is_acceptable(now) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "progress clock too far ahead",
            ));
        }
        self.0 = clock;
        Ok(version.to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_slow_wall_clock_preserves_the_order_of_presses() {
        let mut clock = Clock::default();
        let seen = Version {
            millis: 10_000,
            counter: 1,
            origin: 4,
        };
        let first = clock.issue(8_000, seen).unwrap();
        assert_eq!(&first[..24], "000000000000271000000002");
        let second = clock.issue(7_000, Version::default()).unwrap();
        assert!(second > first);
    }

    #[test]
    fn the_counter_carries_to_the_next_millisecond() {
        let mut clock = Clock::default();
        let stamp = clock
            .issue(
                1,
                Version {
                    millis: 1,
                    counter: u32::MAX,
                    origin: 10,
                },
            )
            .unwrap();
        assert_eq!(&stamp[..24], "000000000000000200000000");
    }

    #[test]
    fn a_press_far_ahead_of_this_clock_gets_no_version_and_moves_nothing() {
        let mut clock = Clock::default();
        let ahead = Version {
            millis: 300_002,
            ..Version::default()
        };
        assert!(clock.issue(1, ahead).is_err());
        let next = clock.issue(1, Version::default()).unwrap();
        assert_eq!(&next[..24], "000000000000000100000000");
    }

    #[test]
    fn invalid_clocks_cannot_move_the_next_press_into_the_future() {
        let mut clock = Clock::default();
        assert!(clock.observe("bad").is_err());
        assert!(
            clock
                .observe(&format!(
                    "{:016x}{:040x}",
                    progress_clock::now() + 600_000,
                    1
                ))
                .is_err()
        );
        assert!(clock.observe(&"f".repeat(56)).is_err());
        assert!(clock.observe(&"A".repeat(56)).is_err());
        assert_eq!(
            &clock.issue(2, Version::default()).unwrap()[..24],
            "000000000000000200000000"
        );
    }
}
