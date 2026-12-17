// A press on the screen follows what the player and the store have
// already shown it, even if this machine's wall clock runs behind.
//
// The clock is in memory only, so playback never depends on a disk
// write. After a restart, the wall clock and the positions the screen
// reads from the store put the next press after the earlier ones. The
// order can be wrong only if the wall clock is still behind the last
// press and the store does not have that press yet.
use std::fs::File;
use std::io::{self, Read};

use crate::catalog::progress::Version;

#[derive(Default)]
pub(super) struct Clock {
    last: Version,
    origin: Option<u128>,
}

impl Clock {
    pub(super) fn observe(&mut self, value: &str) -> io::Result<()> {
        let version = Version::parse(value)
            .filter(|v| v.plausible(Version::now()))
            .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidData, "invalid progress clock"))?;
        self.last = self.last.max(version);
        Ok(())
    }

    pub(super) fn issue(&mut self, now: u64, seen: Version) -> io::Result<String> {
        let last = self.last.max(seen);
        if self.origin.is_none() {
            let mut bytes = [0; 16];
            File::open("/dev/urandom")?.read_exact(&mut bytes)?;
            self.origin = Some(u128::from_be_bytes(bytes));
        }
        let (millis, counter) = if now > last.millis {
            (now, 0)
        } else {
            let (counter, carry) = last.counter.overflowing_add(1);
            (last.millis + u64::from(carry), counter)
        };
        let version = Version {
            millis,
            counter,
            origin: self.origin.unwrap(),
        };
        if !version.plausible(now) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "progress clock too far ahead",
            ));
        }
        self.last = version;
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
    fn invalid_clocks_cannot_move_the_next_press_into_the_future() {
        let mut clock = Clock::default();
        assert!(clock.observe("bad").is_err());
        assert!(
            clock
                .observe(&format!("{:016x}{:040x}", Version::now() + 600_000, 1))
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
