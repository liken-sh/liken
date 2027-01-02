use std::fs::File;
use std::io::{self, Read};

use crate::Version;

/// The source of versions in one program. It gives each new observation a
/// version after every one that it has seen, also when this machine's clock is
/// behind.
#[derive(Clone, Default, Debug)]
pub struct Clock {
    last: Version,
    // A random number for this writer. The first version chooses it.
    origin: Option<u128>,
}

impl Clock {
    /// A clock with a known number for the writer, for a test.
    pub fn with_origin(origin: u128) -> Self {
        Self {
            last: Version::default(),
            origin: Some(origin),
        }
    }

    /// Makes the next version later than this one. Give it only a version that
    /// was accepted ([`Version::accept`]), or a wrong clock elsewhere moves this
    /// one.
    pub fn observe(&mut self, version: Version) {
        self.last = self.last.max(version);
    }

    /// The version of one new observation at `now`. It fails only when the
    /// system has no random number for the first one.
    pub fn next(&mut self, now: u64) -> io::Result<Version> {
        let origin = match self.origin {
            Some(origin) => origin,
            None => random()?,
        };
        let (millis, counter) = if now > self.last.millis {
            (now, 0)
        } else {
            let (counter, carry) = self.last.counter.overflowing_add(1);
            (self.last.millis + u64::from(carry), counter)
        };
        self.origin = Some(origin);
        self.last = Version {
            millis,
            counter,
            origin,
        };
        Ok(self.last)
    }
}

fn random() -> io::Result<u128> {
    let mut bytes = [0; 16];
    File::open("/dev/urandom")?.read_exact(&mut bytes)?;
    Ok(u128::from_be_bytes(bytes))
}

#[cfg(test)]
mod tests {
    use serde_json::Value;

    use super::*;

    #[test]
    fn a_clock_gives_the_versions_that_the_go_clock_gives() {
        let runs: Vec<Value> =
            serde_json::from_str(include_str!("../testdata/clock.json")).unwrap();
        for run in runs {
            let origin = u128::from_str_radix(run["origin"].as_str().unwrap(), 16).unwrap();
            let mut clock = Clock::with_origin(origin);
            for step in run["steps"].as_array().unwrap() {
                if let Some(seen) = step["observe"].as_str() {
                    clock.observe(Version::parse(seen).unwrap());
                } else {
                    let version = clock.next(step["now"].as_u64().unwrap()).unwrap();
                    assert_eq!(version.to_string(), step["version"], "{step}");
                }
            }
        }
    }

    #[test]
    fn two_writers_never_give_the_same_version() {
        let (mut one, mut other) = (Clock::default(), Clock::default());
        assert_ne!(one.next(1).unwrap(), other.next(1).unwrap());
    }

    #[test]
    fn an_older_observation_does_not_move_the_clock_back() {
        let mut clock = Clock::with_origin(1);
        let first = clock.next(1_000).unwrap();
        clock.observe(Version::of_second(0));
        assert!(clock.next(500).unwrap() > first);
    }
}
