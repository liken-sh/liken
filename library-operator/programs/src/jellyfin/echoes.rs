//! The positions that the role wrote in the last minutes. Jellyfin posts each write back as an
//! event, and the role must not record its own write as a play.

use std::collections::HashMap;
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::Duration;

/// How far a position that comes back may be from the one that the role wrote, in seconds.
const WINDOW: u64 = 1;

/// How long a write can still come back. Jellyfin posts the event at once.
const LIFE: Duration = Duration::from_secs(5 * 60);

/// The last write for each user and item.
#[derive(Default)]
pub struct Echoes(Mutex<HashMap<(String, String), Write>>);

struct Write {
    position: i64,
    at: Duration,
}

impl Echoes {
    fn held(&self) -> MutexGuard<'_, HashMap<(String, String), Write>> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Notes a write, and drops those that can't come back any more.
    pub fn remember(&self, user: &str, item: &str, position: i64, now: Duration) {
        let mut writes = self.held();
        writes.retain(|_, write| now.saturating_sub(write.at) <= LIFE);
        writes.insert(
            (user.to_string(), item.to_string()),
            Write { position, at: now },
        );
    }

    /// Whether this position is the last write for the user and the item.
    pub fn has(&self, user: &str, item: &str, position: i64, now: Duration) -> bool {
        let writes = self.held();
        writes
            .get(&(user.to_string(), item.to_string()))
            .is_some_and(|write| {
                now.saturating_sub(write.at) <= LIFE && write.position.abs_diff(position) <= WINDOW
            })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_write_comes_back_near_its_position_and_within_its_life() {
        let echoes = Echoes::default();
        echoes.remember("user-a", "item-film", 100, Duration::ZERO);
        let has = |position, now| echoes.has("user-a", "item-film", position, now);
        assert_eq!(
            [98, 99, 100, 101, 102].map(|at| has(at, LIFE)),
            [false, true, true, true, false]
        );
        assert!(!has(100, LIFE + Duration::from_nanos(1)));
        assert!(!echoes.has("user-b", "item-film", 100, LIFE));
    }

    #[test]
    fn a_write_forgets_those_that_are_old() {
        let echoes = Echoes::default();
        echoes.remember("user-a", "item-film", 100, Duration::ZERO);
        echoes.remember("user-a", "item-other-film", 100, LIFE * 2);
        assert_eq!(echoes.held().len(), 1);
    }
}
