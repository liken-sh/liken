//! How long the client waits before it dials again, so a broker that is down
//! is not dialed in a tight loop.

use std::time::{Duration, Instant};

/// The limits of the wait. It starts at `shortest`, doubles with each
/// failure up to `longest`, and starts again when a session opens.
#[derive(Debug, Clone, Copy)]
pub(crate) struct Backoff {
    pub shortest: Duration,
    pub longest: Duration,
}

/// The limits that `media-operator/bus.go` and `library-operator/bus.go` use.
impl Default for Backoff {
    fn default() -> Self {
        Self {
            shortest: Duration::from_secs(1),
            longest: Duration::from_secs(30),
        }
    }
}

impl Backoff {
    pub fn after(&self, wait: Duration) -> Duration {
        (wait * 2).min(self.longest)
    }
}

/// Returns a random wait between half of `backoff` and all of it. When a
/// broker restarts, every client loses its connection at the same moment,
/// and without the random part each one would connect again at the same
/// moment after each wait. The lower half stays, so a broker that is down
/// still gets at most one connection for each half backoff from a client.
///
/// The standard library's `RandomState` reads its keys from the operating
/// system's random source once in each thread, and changes them for each
/// new `RandomState`. So the hash of the time differs between processes and
/// between calls, and the crate needs no random number crate for a wait.
pub(crate) fn jitter(backoff: Duration) -> Duration {
    use std::hash::{BuildHasher, RandomState};
    let half = backoff / 2;
    let spread = (backoff - half).as_nanos() as u64;
    let random = RandomState::new().hash_one(Instant::now());
    half + Duration::from_nanos(random % (spread + 1))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_wait_doubles_up_to_the_longest() {
        let backoff = Backoff::default();
        let waits: Vec<Duration> =
            std::iter::successors(Some(backoff.shortest), |wait| Some(backoff.after(*wait)))
                .take(7)
                .collect();

        assert_eq!(waits, [1, 2, 4, 8, 16, 30, 30].map(Duration::from_secs));
    }

    #[test]
    fn each_wait_is_a_random_part_of_the_backoff() {
        for backoff in [1, 8, 30].map(Duration::from_secs) {
            let waits: Vec<Duration> = (0..20).map(|_| jitter(backoff)).collect();

            assert!(
                waits
                    .iter()
                    .all(|wait| (backoff / 2..=backoff).contains(wait)),
                "the waits for a backoff of {backoff:?} are {waits:?}, want each between half of it and all of it"
            );
            assert!(
                waits.iter().any(|wait| *wait != waits[0]),
                "the waits for a backoff of {backoff:?} are all {:?}, want random waits",
                waits[0]
            );
        }
    }
}
