//! Which item of Jellyfin is which work, and which user is which Person. Jellyfin has no search by
//! the id of a provider, so the index is made from two lists: every series, and then every movie and
//! episode.
//!
//! A reading adds each item to the index as it comes and holds no list. So the memory that it takes
//! is that of the index.

use std::collections::HashMap;
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use super::api::{Api, List};
use super::item::{self, Aliases, Item, ItemId, Kind};
use super::limit::Limit;
use super::retry;
use crate::clock::Clock;
use crate::log::Log;

/// How old the index may be at a search.
const LIFETIME: Duration = Duration::from_secs(60 * 60);

/// The least time between two readings. A search that finds nothing asks for a new reading, so a
/// work that Jellyfin doesn't have costs one reading a minute, and not one for each position.
const FLOOR: Duration = Duration::from_secs(60);

/// The most episodes that one file can have. The scanner reads a name with a longer range as one
/// episode, and the catalog and Jellyfin have to agree on the episodes of a file.
const LONGEST_RANGE: i64 = 4;

/// The index. Every part of the role searches in the same one.
pub struct Index {
    api: Api,
    clock: Clock,
    log: Log,
    held: Mutex<Held>,
}

#[derive(Default)]
struct Held {
    works: Works,
    /// The ids of the users, by the name of the Person in lower case.
    users: HashMap<String, String>,
    items_read: Reads,
    users_read: Reads,
}

/// What one reading makes. A reading that fails leaves the index as it was: an index that is half
/// made lacks works that Jellyfin has, and nothing is written for a work that isn't in it.
#[derive(Default)]
struct Works {
    movies: HashMap<String, ItemId>,
    episodes: HashMap<String, ItemId>,
    spans: HashMap<ItemId, Span>,
    series: HashMap<String, Aliases>,
}

/// The episodes of an item that has several, and the run time of its file in seconds. Jellyfin has
/// one position for the item. The default is that of an item with one episode.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Span {
    first: i64,
    last: i64,
    pub run_time: i64,
}

impl Span {
    /// Returns the place of an episode in its item, from 1, and how many episodes the item has.
    pub fn part_of(self, episode: i64) -> (i64, i64) {
        if self.last <= self.first || !(self.first..=self.last).contains(&episode) {
            return (1, 1);
        }
        (episode - self.first + 1, self.last - self.first + 1)
    }
}

impl Index {
    pub fn new(api: Api, clock: Clock, log: Log) -> Self {
        Index {
            api,
            clock,
            log,
            held: Mutex::default(),
        }
    }

    fn held(&self) -> MutexGuard<'_, Held> {
        self.held.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Reads everything once, so that the first search has an answer.
    pub fn prime(&self, limit: &Limit) {
        self.read_items(Duration::ZERO, limit);
        self.read_users(Duration::ZERO, limit);
    }

    /// Returns the item of a work. Where the index doesn't have it, Jellyfin can have got it since.
    pub fn item_of(
        &self,
        aliases: &Aliases,
        season: i64,
        episode: i64,
        limit: &Limit,
    ) -> Option<ItemId> {
        self.read_items(LIFETIME, limit);
        let find = || self.held().works.find(aliases, season, episode);
        find().or_else(|| self.read_items(FLOOR, limit).then(find).flatten())
    }

    /// Returns the id of the user with the name of a Person, in any case.
    pub fn user_of(&self, person: &str, limit: &Limit) -> Option<String> {
        let name = person.to_lowercase();
        let find = || self.held().users.get(&name).cloned();
        find().or_else(|| self.read_users(FLOOR, limit).then(find).flatten())
    }

    pub fn span_of(&self, item: &str) -> Span {
        self.held()
            .works
            .spans
            .get(item)
            .copied()
            .unwrap_or_default()
    }

    /// Returns the ids of a series, which are those of the work that an episode belongs to. A
    /// series that is newer than the index is read by itself, once.
    pub fn series_aliases(&self, series: &str, limit: &Limit) -> Aliases {
        if series.is_empty() {
            return Aliases::new();
        }
        if let Some(aliases) = self.held().works.series.get(series) {
            return aliases.clone();
        }
        match self.api.item(series, limit) {
            Ok(item) => {
                let aliases = item.aliases();
                self.held()
                    .works
                    .series
                    .insert(series.to_string(), aliases.clone());
                aliases
            }
            Err(error) => {
                self.log.line(&format!(
                    "could not read the series {series} from jellyfin: {error}"
                ));
                Aliases::new()
            }
        }
    }

    /// Reads the items again when the last reading is older than `age`, and returns whether the
    /// index is a new one.
    fn read_items(&self, age: Duration, limit: &Limit) -> bool {
        if !self.held().items_read.begin(self.clock.running(), age) {
            return false;
        }
        let works = Works::read(&self.api, &limit.for_the_index());
        let mut held = self.held();
        held.items_read.end(self.clock.running(), works.is_ok());
        match works {
            Ok(works) => {
                let before = std::mem::replace(&mut held.works, works);
                drop(held);
                drop(before);
                true
            }
            Err(error) => {
                self.log
                    .line(&format!("could not read the items of jellyfin: {error}"));
                false
            }
        }
    }

    fn read_users(&self, age: Duration, limit: &Limit) -> bool {
        if !self.held().users_read.begin(self.clock.running(), age) {
            return false;
        }
        let users = self.api.users(limit);
        let mut held = self.held();
        held.users_read.end(self.clock.running(), users.is_ok());
        match users {
            Ok(users) => {
                held.users = users
                    .into_iter()
                    .map(|user| (user.name.to_lowercase(), user.id))
                    .collect();
                true
            }
            Err(error) => {
                self.log
                    .line(&format!("could not read the users of jellyfin: {error}"));
                false
            }
        }
    }
}

impl Works {
    /// Reads the two lists. The series come first, because an episode has only the id of its
    /// series, and the index needs the ids that the series has at the providers.
    fn read(api: &Api, limit: &Limit) -> Result<Self, String> {
        let mut works = Works::default();
        api.items(List::Series, limit, &mut |item| {
            if item.kind() == Kind::Series {
                works.series.insert(item.id.clone(), item.aliases());
            }
        })?;
        api.items(List::Works, limit, &mut |item| works.add(&item))?;
        Ok(works)
    }

    fn add(&mut self, item: &Item) {
        let id = ItemId::from(item.id.as_str());
        match item.kind() {
            Kind::Movie => {
                let keys = item
                    .aliases()
                    .into_iter()
                    .map(|(provider, alias)| key(&provider, &alias));
                self.movies.extend(keys.map(|key| (key, id.clone())));
            }
            Kind::Episode => {
                let (first, last) = (item.index_number, last_episode(item));
                for (provider, alias) in self.series.get(&item.series_id).into_iter().flatten() {
                    for episode in first..=last {
                        let key =
                            episode_key(&key(provider, alias), item.parent_index_number, episode);
                        self.episodes.insert(key, id.clone());
                    }
                }
                if last > first {
                    let run_time = item::seconds(item.run_time_ticks);
                    self.spans.insert(
                        id,
                        Span {
                            first,
                            last,
                            run_time,
                        },
                    );
                }
            }
            Kind::Series | Kind::Other => {}
        }
    }

    /// Returns the item of the first id that has one, in the order of the providers. So two ids of
    /// one work always give the same item.
    fn find(&self, aliases: &Aliases, season: i64, episode: i64) -> Option<ItemId> {
        let is_episode = season > 0 || episode > 0;
        let found = aliases
            .iter()
            .find_map(|(provider, alias)| match key(provider, alias) {
                key if is_episode => self.episodes.get(&episode_key(&key, season, episode)),
                key => self.movies.get(&key),
            });
        found.cloned()
    }
}

fn key(provider: &str, alias: &str) -> String {
    format!("{}:{alias}", provider.to_lowercase())
}

/// An episode has the ids of its series in the catalog, with its two numbers beside them.
fn episode_key(series: &str, season: i64, episode: i64) -> String {
    format!("{series}/{season}/{episode}")
}

fn last_episode(item: &Item) -> i64 {
    let (first, last) = (item.index_number, item.index_number_end);
    let is_range = last > first && last.saturating_sub(first) < LONGEST_RANGE;
    if is_range { last } else { first }
}

/// When one of the two readings ran, and how it ended.
#[derive(Default)]
struct Reads {
    running: bool,
    began: Duration,
    /// When the last one that succeeded began.
    succeeded: Option<Duration>,
    /// How many failed since then, and when the next one may begin.
    failures: u32,
    next: Duration,
}

impl Reads {
    /// Returns whether a reading may begin for a caller that takes one of this age, and holds off
    /// every other caller until its end. After a failure, the age doesn't count: a Jellyfin that
    /// refused the first reading of a new pod is read again within seconds.
    fn begin(&mut self, now: Duration, age: Duration) -> bool {
        let is_new = self
            .succeeded
            .is_some_and(|began| now.saturating_sub(began) < age);
        let may = match self.failures {
            0 => !is_new,
            _ => now >= self.next,
        };
        if self.running || !may {
            return false;
        }
        (self.running, self.began) = (true, now);
        true
    }

    fn end(&mut self, now: Duration, succeeded: bool) {
        self.running = false;
        if succeeded {
            (self.succeeded, self.failures) = (Some(self.began), 0);
        } else {
            self.failures += 1;
            self.next = now + retry::wait(self.failures);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SECOND: Duration = Duration::from_secs(1);

    #[test]
    fn a_range_of_more_than_four_episodes_is_one_episode() {
        for (first, end, want) in [
            (10, 0, 10),
            (10, 10, 10),
            (10, 11, 11),
            (10, 13, 13),
            (10, 14, 10),
            (-5, i64::MAX, -5),
        ] {
            let item = Item {
                index_number: first,
                index_number_end: end,
                ..Item::default()
            };
            assert_eq!(last_episode(&item), want, "{first} to {end}");
        }
    }

    #[test]
    fn an_episode_has_a_part_only_in_an_item_of_several() {
        let span = Span {
            first: 10,
            last: 12,
            run_time: 0,
        };
        assert_eq!(
            [9, 10, 12, 13].map(|episode| span.part_of(episode)),
            [(1, 1), (1, 3), (3, 3), (1, 1)]
        );
        assert_eq!(Span::default().part_of(0), (1, 1));
    }

    #[test]
    fn a_reading_begins_again_when_the_last_one_is_old() {
        let mut reads = Reads::default();
        assert!(reads.begin(SECOND, LIFETIME));
        assert!(
            !reads.begin(SECOND, Duration::ZERO),
            "another one is running"
        );
        reads.end(9 * SECOND, true);
        assert!(
            !reads.begin(SECOND * 60, FLOOR),
            "the age counts from the beginning"
        );
        assert!(reads.begin(SECOND * 61, FLOOR));
    }

    #[test]
    fn a_reading_that_failed_begins_again_after_its_wait() {
        let mut reads = Reads::default();
        let mut now = Duration::ZERO;
        for wait in [5, 10, 20, 40, 60, 60] {
            assert!(reads.begin(now, LIFETIME));
            reads.end(now, false);
            now += SECOND * wait;
            assert!(!reads.begin(now - Duration::from_millis(1), Duration::ZERO));
        }
    }
}
