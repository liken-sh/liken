// A press on the screen follows what the player and the store have
// already shown it, even if this machine's wall clock runs behind.
use std::fs::{self, File};
use std::io::{self, Read, Write};
use std::path::PathBuf;

use crate::catalog::progress::Version;

#[derive(Default)]
pub(super) struct Clock {
    last: Version,
    origin: Option<u128>,
    directory: Option<PathBuf>,
}

const CHECKPOINT: &str = "progress-clock";

impl Clock {
    pub(super) fn restore(&mut self, directory: PathBuf) -> io::Result<()> {
        fs::create_dir_all(&directory)?;
        // A damaged checkpoint or a wall clock jump must not keep the
        // screen from opening. The next press saves a new checkpoint.
        match fs::read_to_string(directory.join(CHECKPOINT)).and_then(|value| self.observe(&value))
        {
            Ok(()) => {}
            Err(e) if e.kind() == io::ErrorKind::NotFound => {}
            Err(e) if e.kind() == io::ErrorKind::InvalidData => {
                eprintln!("media-browser: ignoring the saved progress clock: {e}");
            }
            Err(e) => return Err(e),
        }
        self.directory = Some(directory);
        Ok(())
    }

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
        let stamp = version.to_string();
        // The screen can restart as soon as it publishes. Save first, outside
        // the art cache's versioned subtree so trimming art leaves this file.
        if let Some(dir) = &self.directory {
            let staging = dir.join(".progress-clock.tmp");
            let mut file = File::create(&staging)?;
            file.write_all(stamp.as_bytes())?;
            file.sync_all()?;
            fs::rename(staging, dir.join(CHECKPOINT))?;
            File::open(dir)?.sync_all()?;
        }
        self.last = version;
        Ok(stamp)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_restart_and_a_slow_wall_clock_preserve_the_order_of_presses() {
        let dir = tempfile::tempdir().unwrap();
        let mut clock = Clock::default();
        clock.restore(dir.path().into()).unwrap();
        let seen = Version {
            millis: 10_000,
            counter: 1,
            origin: 4,
        };
        let first = clock.issue(8_000, seen).unwrap();
        assert_eq!(&first[..24], "000000000000271000000002");
        let mut next = Clock::default();
        next.restore(dir.path().into()).unwrap();
        let second = next.issue(7_000, Version::default()).unwrap();
        assert!(second > first);
        assert_ne!(first[24..], second[24..]);
    }

    fn next_press_replaces_unusable_checkpoint(bytes: &[u8]) {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join(CHECKPOINT);
        fs::write(&file, bytes).unwrap();
        let mut clock = Clock::default();
        clock.restore(dir.path().into()).unwrap();
        let stamp = clock.issue(2, Version::default()).unwrap();
        assert_eq!(&stamp[..24], "000000000000000200000000");
        assert_eq!(fs::read_to_string(file).unwrap(), stamp);
    }

    #[test]
    fn a_truncated_checkpoint_does_not_block_startup() {
        next_press_replaces_unusable_checkpoint(b"00001");
    }

    #[test]
    fn a_non_utf8_checkpoint_does_not_block_startup() {
        next_press_replaces_unusable_checkpoint(&[0xff]);
    }

    #[test]
    fn a_clock_too_far_ahead_does_not_block_startup() {
        let future = format!("{:016x}{:040x}", Version::now() + 600_000, 1);
        next_press_replaces_unusable_checkpoint(future.as_bytes());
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
