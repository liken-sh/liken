//! The order of the writes to the progress of one person in one item. Two Plays, a mark, and an
//! event of Jellyfin can all be about the same progress, each on a thread of its own. The newest
//! observation wins, in whatever order they come.

use std::collections::HashMap;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use progress_clock::Version;

use super::date;
use super::limit::Limit;

/// The order for each user and item. The version is none for a position of a playback pod that has
/// no clock.
#[derive(Default)]
pub struct Deliveries(Mutex<HashMap<(String, String), Arc<Delivery>>>);

impl Deliveries {
    fn held(&self) -> MutexGuard<'_, HashMap<(String, String), Arc<Delivery>>> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn of(&self, user: &str, item: &str) -> Arc<Delivery> {
        Arc::clone(
            self.held()
                .entry((user.to_string(), item.to_string()))
                .or_default(),
        )
    }

    /// Notes what Jellyfin has, only where the role wrote before. Jellyfin can have a whole
    /// library for each person, and the first write for any other item asks Jellyfin itself.
    pub fn note(&self, user: &str, item: &str, version: Version) {
        let found = self
            .held()
            .get(&(user.to_string(), item.to_string()))
            .map(Arc::clone);
        if let Some(delivery) = found {
            delivery.confirm(Some(version));
        }
    }
}

#[derive(Default)]
pub struct Delivery {
    state: Mutex<State>,
    free: Condvar,
}

#[derive(Default)]
struct State {
    is_sending: bool,
    /// The newest version that anybody wanted to write, or that Jellyfin has.
    latest: Option<Version>,
    /// The newest version that Jellyfin has.
    confirmed: Option<Version>,
    /// The Play whose first write asked Jellyfin for its progress. Its next writes need no answer.
    checked: Option<String>,
    /// The date of the last write.
    posted: Option<SystemTime>,
}

impl Delivery {
    fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Waits until nobody else sends. The requests of two writers never mix.
    pub fn turn(&self, limit: &Limit) -> Result<Turn<'_>, String> {
        let mut state = self.state();
        while state.is_sending {
            let left = limit.left()?;
            (state, _) = self
                .free
                .wait_timeout(state, left)
                .unwrap_or_else(PoisonError::into_inner);
        }
        state.is_sending = true;
        Ok(Turn(self))
    }

    /// Notes that Jellyfin has this version. It can come while a request is on its way.
    pub fn confirm(&self, version: Option<Version>) {
        let mut state = self.state();
        state.latest = state.latest.max(version);
        state.confirmed = state.confirmed.max(version);
    }
}

/// The right to send, until it is dropped.
pub struct Turn<'a>(&'a Delivery);

impl Turn<'_> {
    /// Whether this version is still the newest one, and Jellyfin doesn't have it.
    pub fn is_wanted(&self, version: Option<Version>) -> bool {
        let mut state = self.0.state();
        state.latest = state.latest.max(version);
        version == state.latest && (version.is_none() || version > state.confirmed)
    }

    /// Whether what Jellyfin has is as new as this version. After a restart, a message can be older
    /// than a play in Jellyfin. The date of the role's own last write doesn't count, because the
    /// version of that write is known with more precision than its date has.
    pub fn is_superseded(&self, last_played: &str, version: Version) -> bool {
        date::read(last_played)
            .is_some_and(|at| self.0.state().posted != Some(at) && at >= time_of(version))
    }

    pub fn is_checked_for(&self, play: &str) -> bool {
        self.0.state().checked.as_deref() == Some(play)
    }

    pub fn check_for(&self, play: Option<&str>) {
        self.0.state().checked = play.map(str::to_string);
    }

    /// Notes a write that Jellyfin took.
    pub fn sent(&self, version: Option<Version>, at: SystemTime) {
        self.0.confirm(version);
        self.0.state().posted = Some(at);
    }

    pub fn confirm(&self, version: Option<Version>) {
        self.0.confirm(version);
    }
}

impl Drop for Turn<'_> {
    fn drop(&mut self) {
        self.0.state().is_sending = false;
        self.0.free.notify_one();
    }
}

/// The time of an observation.
pub fn time_of(version: Version) -> SystemTime {
    UNIX_EPOCH + Duration::from_millis(version.millis)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::clock::Clock;

    fn version(seconds: i64) -> Version {
        Version::of_second(seconds)
    }

    fn limit() -> Limit {
        Limit::of_one_event(&Clock::by_hand(UNIX_EPOCH))
    }

    #[test]
    fn only_the_newest_version_that_jellyfin_lacks_is_wanted() {
        let delivery = Delivery::default();
        let turn = delivery.turn(&limit()).unwrap();
        assert!(turn.is_wanted(None));
        assert!(turn.is_wanted(Some(version(20))));
        assert!(!turn.is_wanted(Some(version(10))));
        assert!(!turn.is_wanted(None));
        turn.sent(Some(version(20)), time_of(version(20)));
        assert!(!turn.is_wanted(Some(version(20))));
        assert!(turn.is_wanted(Some(version(30))));
    }

    #[test]
    fn the_date_of_the_own_last_write_supersedes_nothing() {
        let delivery = Delivery::default();
        let turn = delivery.turn(&limit()).unwrap();
        assert!(turn.is_superseded("1970-01-01T00:00:20Z", version(20)));
        assert!(!turn.is_superseded("1970-01-01T00:00:19.9999999Z", version(20)));
        assert!(!turn.is_superseded("", version(20)));
        turn.sent(Some(version(20)), time_of(version(20)));
        assert!(!turn.is_superseded("1970-01-01T00:00:20Z", version(20)));
        assert!(turn.is_superseded("1970-01-01T00:00:21Z", version(20)));
    }

    #[test]
    fn a_writer_that_gets_no_turn_gives_up_at_its_limit() {
        let delivery = Delivery::default();
        let clock = Clock::by_hand(UNIX_EPOCH);
        let limit = Limit::of_one_event(&clock);
        let turn = delivery.turn(&limit).unwrap();
        clock.pass(Duration::from_secs(10));
        assert!(delivery.turn(&limit).is_err());
        drop(turn);
        assert!(delivery.turn(&limit).is_ok());
    }

    #[test]
    fn what_jellyfin_has_is_noted_only_where_the_role_wrote() {
        let deliveries = Deliveries::default();
        deliveries.note("user-a", "item-film", version(20));
        assert!(deliveries.held().is_empty());
        let delivery = deliveries.of("user-a", "item-film");
        deliveries.note("user-a", "item-film", version(20));
        assert!(
            !delivery
                .turn(&limit())
                .unwrap()
                .is_wanted(Some(version(20)))
        );
    }
}
